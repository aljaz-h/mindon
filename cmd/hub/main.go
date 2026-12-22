// Command mindon is the Mindon hub: web app, API, agent gateway and built-in
// local agent in one binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/aljaz-h/mindon/internal/hub/images"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aljaz-h/mindon/deploy"
	"github.com/aljaz-h/mindon/internal/agent"
	"github.com/aljaz-h/mindon/internal/hub/api"
	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/backup"
	"github.com/aljaz-h/mindon/internal/hub/config"
	"github.com/aljaz-h/mindon/internal/hub/demo"
	"github.com/aljaz-h/mindon/internal/hub/gateway"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/hub/logs"
	"github.com/aljaz-h/mindon/internal/hub/logstore"
	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/hub/update"
	"github.com/aljaz-h/mindon/internal/protocol"
	"github.com/aljaz-h/mindon/internal/version"
	"github.com/aljaz-h/mindon/web"
)

// LocalSystemID is the id of the hub's own machine.
const LocalSystemID = "local"

// incidentRetention is how long resolved incidents and alerts are kept.
const incidentRetention = 90 * 24 * time.Hour

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("mindon", version.Version)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		if err := resetPassword(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "mindon:", err)
			os.Exit(1)
		}
		return
	}
	err := run()
	if errors.Is(err, errRestart) {
		reexec()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mindon:", err)
		os.Exit(1)
	}
}

// errRestart ends run so main can start the hub again in place.
var errRestart = errors.New("restart requested")

// reexec replaces this process with a fresh copy of itself: same PID, so
// containers and service managers do not notice.
func reexec() {
	exe, err := os.Executable()
	if err == nil {
		err = syscall.Exec(exe, os.Args, os.Environ())
	}
	fmt.Fprintln(os.Stderr, "mindon: restart failed:", err)
	os.Exit(1)
}

func run() error {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if restored, err := backup.ApplyPending(cfg.DataDir, cfg.DBPath(), time.Now()); err != nil {
		return fmt.Errorf("restore backup: %w", err)
	} else if restored {
		log.Warn("restored the database from an uploaded backup; the previous one was kept as mindon.db.before-restore-*")
	}
	st, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()
	if err := st.MarkAllRemoteOffline(ctx); err != nil {
		return err
	}

	broker := live.NewBroker()
	in := ingest.New(st, broker, log)
	if err := in.LoadPaused(ctx); err != nil {
		return fmt.Errorf("load paused servers: %w", err)
	}
	rl := relay.New()
	gw := gateway.New(st, in, rl, log)
	ls, err := logstore.Open(cfg.LogsDir(), int64(logs.DefaultSettings.DailyCapMB)<<20)
	if err != nil {
		return err
	}
	defer ls.Close()
	lg := logs.New(st, rl, ls, in, log)
	go lg.Run(ctx)

	box, err := secretbox.New(cfg.Secret)
	if err != nil {
		return err
	}
	notifier := notify.New(st, box, log)
	checker := &monitor.Checker{Containers: containerLookup(st, in, rl)}
	eng := monitor.New(st, checker, notifier, broker, in.AddEvent, log)
	srv := &api.Server{Cfg: cfg, Store: st, Ingest: in, Live: broker, Gateway: gw, Relay: rl, Logs: lg, Monitors: eng, Checker: checker,
		Notifier: notifier, Log: log, Web: web.Dist(), InstallSh: deploy.InstallScript, Box: box}
	srv.Backups = backup.New(st, box, cfg.DataDir, log)
	if n, err := st.CountUsers(ctx); err == nil && n == 0 && !cfg.Demo {
		srv.SetupCode = cfg.SetupCode
		if srv.SetupCode == "" {
			srv.SetupCode = auth.NewRecoveryCodes(1)[0]
		}
		fmt.Fprintf(os.Stderr, "\n  First start: open Mindon in your browser and enter this setup code\n  to create the admin account:  %s\n\n", srv.SetupCode)
		log.Info("waiting for the first admin account; the setup code is printed above")
	}
	go srv.Backups.Run(ctx)
	srv.Updates = update.New(version.Version, cfg.UpdateCheck && !cfg.Demo, log)
	go srv.Updates.Run(ctx)
	srv.Images = images.New(st, box, broker, notifier, log)
	srv.Images.BaseURL = srv.BaseURL
	srv.Images.Disabled = !cfg.ImageUpdates
	restart := make(chan struct{}, 1)
	srv.Restart = func() {
		select {
		case restart <- struct{}{}:
		default:
		}
	}
	eng.BaseURL = srv.BaseURL
	lg.OnAlert = func(ctx context.Context, title, body string) {
		notifier.Dispatch(context.WithoutCancel(ctx), notifier.DefaultChannels(ctx), 0, notify.Message{Kind: "log_alert", Title: title, Body: body, Time: time.Now()})
	}

	mgr, _, err := startIncidents(ctx, st, in, rl, ls, notifier, broker, eng, srv, log)
	if err != nil {
		return fmt.Errorf("start incidents: %w", err)
	}
	srv.Incidents = mgr

	if cfg.LocalAgent {
		if err := startLocalAgent(ctx, cfg, st, in, rl, log); err != nil {
			return err
		}
	}
	if cfg.Demo {
		d := demo.New(st, in, rl, ls, log)
		d.Notifier = notifier
		checker.Fake = demo.FakeCheck
		if err := d.Start(ctx); err != nil {
			return err
		}
		srv.Demo = d
		// Image checks ask a fake registry; run one once the fake agents reported.
		srv.Images.Lookup = demo.Registry{}
		go func() {
			select {
			case <-ctx.Done():
			case <-time.After(15 * time.Second):
				srv.Images.CheckNow()
			}
		}()
		log.Info("demo mode", "email", demo.AdminEmail, "password", demo.AdminPassword)
	}
	go srv.Images.Run(ctx)
	go func() {
		if err := eng.Run(ctx); err != nil {
			log.Error("monitors", "err", err)
		}
	}()
	go maintenance(ctx, st, lg, cfg.Retention, log)

	httpSrv := &http.Server{Addr: cfg.Addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	if os.Getenv("MINDON_SECRET") != "" && len(cfg.Secret) < 32 {
		log.Warn("MINDON_SECRET is short: use at least 32 random characters, for example from: openssl rand -hex 32")
	}
	log.Info("mindon hub started", "version", version.Version, "addr", cfg.Addr, "data", cfg.DataDir, "local_agent", cfg.LocalAgent)

	restarting := false
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	case <-restart:
		restarting = true
	}
	log.Info("shutting down", "restart", restarting)
	stop() // ends every background loop
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = httpSrv.Shutdown(sctx)
	if restarting {
		return errRestart
	}
	return err
}

// startLocalAgent monitors the machine the hub runs on, in-process.
func startLocalAgent(ctx context.Context, cfg config.Config, st *store.Store, in *ingest.Service, rl *relay.Relay, log *slog.Logger) error {
	col := agent.NewCollector(cfg.DockerSocket, log)
	if cfg.DiskHealth {
		col.EnableDiskHealth()
	}
	info := col.SystemInfo(ctx)
	name := cfg.LocalName
	if name == "" {
		name = info.Hostname
	}
	if name == "" {
		name = "local"
	}
	if err := st.EnsureLocalSystem(ctx, LocalSystemID, name); err != nil {
		return fmt.Errorf("create local system: %w", err)
	}
	ctrl := col.Controller(!cfg.DisableActions)
	hello := protocol.Hello{AgentVersion: version.Version + " · built-in", ProtocolMajor: version.ProtocolMajor, Features: ctrl.Features(), SystemInfo: info}
	if err := in.Hello(ctx, LocalSystemID, hello); err != nil {
		return err
	}
	rl.Attach(LocalSystemID, localLink{ctx: ctx, ctrl: ctrl, rl: rl})
	if !col.HasDocker() {
		log.Info("no Docker socket visible: monitoring the host only", "socket", cfg.DockerSocket)
	}
	go col.Run(ctx, agent.DefaultInterval, func(env protocol.Envelope) {
		if err := in.Handle(ctx, LocalSystemID, env); err != nil && ctx.Err() == nil {
			log.Warn("local agent ingest", "type", env.Type, "err", err)
		}
	})
	return nil
}

// localLink connects the relay to the built-in agent's controller in-process.
type localLink struct {
	ctx  context.Context
	ctrl *agent.Controller
	rl   *relay.Relay
}

func (l localLink) Send(_ context.Context, env protocol.Envelope) error {
	l.ctrl.Handle(l.ctx, env, func(reply protocol.Envelope) { l.rl.Handle(LocalSystemID, reply) })
	return nil
}

// containerLookup tells docker monitors whether a container is running.
func containerLookup(st *store.Store, in *ingest.Service, rl *relay.Relay) monitor.ContainerLookup {
	return func(systemID, name string) (string, string, bool, bool) {
		if !rl.Online(systemID) {
			return "", "", false, false
		}
		for _, c := range in.Snapshot(systemID).Containers {
			if c.Name == name {
				return c.State, c.Health, true, true
			}
		}
		return "", "", false, true
	}
}

// maintenance rolls up metrics every minute and prunes old data hourly.
func maintenance(ctx context.Context, st *store.Store, lg *logs.Service, ret store.Retention, log *slog.Logger) {
	rollup := time.NewTicker(time.Minute)
	defer rollup.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	if err := st.Prune(ctx, time.Now(), ret); err != nil {
		log.Warn("prune", "err", err)
	}
	lg.Prune(time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case <-rollup.C:
			if err := st.Rollup(ctx, time.Now()); err != nil && ctx.Err() == nil {
				log.Warn("rollup", "err", err)
			}
		case <-prune.C:
			if err := st.Prune(ctx, time.Now(), ret); err != nil && ctx.Err() == nil {
				log.Warn("prune", "err", err)
			}
			lg.Prune(time.Now())
			if err := st.PruneMonitors(ctx, time.Now()); err != nil && ctx.Err() == nil {
				log.Warn("prune monitors", "err", err)
			}
			if err := st.PruneIncidents(ctx, time.Now().Add(-incidentRetention).UnixMilli()); err != nil && ctx.Err() == nil {
				log.Warn("prune incidents", "err", err)
			}
			if _, err := st.PruneStartIcons(ctx); err != nil && ctx.Err() == nil {
				log.Warn("prune start page icons", "err", err)
			}
		}
	}
}

// healthcheck is used by the container HEALTHCHECK (no curl in the image).
func healthcheck() int {
	addr := os.Getenv("MINDON_ADDR")
	if addr == "" {
		addr = ":8090"
	}
	if addr[0] == ':' {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + addr + "/api/health")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	_ = l.UnmarshalText([]byte(level))
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l}))
}
