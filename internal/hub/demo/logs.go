package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/logstore"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/logparse"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// link answers the hub's requests for one fake system: log streams made up
// to look like each container's real output; actions and shells explain that
// nothing real exists.
type link struct {
	d  *Demo
	p  *profile
	mu sync.Mutex
	// streams by subscription id
	subs map[string]context.CancelFunc
}

func (d *Demo) attach(ctx context.Context, p *profile) {
	if d.relay == nil {
		return
	}
	d.relay.Attach(p.id, &link{d: d, p: p, subs: map[string]context.CancelFunc{}})
}

func (l *link) Send(ctx context.Context, env protocol.Envelope) error {
	reply := func(typ string, payload any) {
		if e, err := protocol.New(typ, payload); err == nil {
			l.d.relay.Handle(l.p.id, e)
		}
	}
	switch env.Type {
	case protocol.TypeLogsSubscribe:
		var req protocol.LogsSubscribe
		if err := env.Decode(&req); err != nil {
			return err
		}
		sctx, cancel := context.WithCancel(l.d.ctx)
		l.mu.Lock()
		l.subs[req.Sub] = cancel
		l.mu.Unlock()
		go l.stream(sctx, req, reply)
	case protocol.TypeLogsUnsubscribe:
		var req protocol.LogsUnsubscribe
		if err := env.Decode(&req); err != nil {
			return err
		}
		l.mu.Lock()
		if c, ok := l.subs[req.Sub]; ok {
			c()
			delete(l.subs, req.Sub)
		}
		l.mu.Unlock()
	case protocol.TypeActionRun:
		var req protocol.ActionRun
		if err := env.Decode(&req); err != nil {
			return err
		}
		if req.Action == protocol.ActionInspect {
			c, _ := l.container(req.DockerID)
			b, _ := json.MarshalIndent(map[string]any{
				"Id": req.DockerID, "Name": "/" + c.name,
				"Config":     map[string]any{"Image": c.image, "Env": []string{"TZ=Europe/Ljubljana", "DB_PASSWORD=••••••"}, "Labels": c.labels},
				"State":      map[string]any{"Status": c.state, "Running": c.state == "running"},
				"HostConfig": map[string]any{"RestartPolicy": map[string]any{"Name": "unless-stopped"}},
			}, "", "  ")
			reply(protocol.TypeActionResult, protocol.ActionResult{ID: req.ID, OK: true, Message: string(b)})
			return nil
		}
		go func() {
			time.Sleep(600 * time.Millisecond)
			msg := "Demo mode: nothing was changed"
			if c, ok := l.container(req.DockerID); ok && req.Action == protocol.ActionPullRecreate {
				// Pretend the newer image was pulled: the next sample reports its digest.
				l.d.markUpdated(l.p.id, c.name)
				l.d.emit(l.d.ctx, l.p.id, protocol.TypeMetricsContainers, l.p.containerSample(time.Now(), l.d.isUpdated))
				msg = "Demo mode: pretended to pull the newer image and recreate " + c.name
			}
			reply(protocol.TypeActionResult, protocol.ActionResult{ID: req.ID, OK: true, Message: msg})
		}()
	case protocol.TypeExecStart:
		var req protocol.ExecStart
		if err := env.Decode(&req); err != nil {
			return err
		}
		go func() {
			reply(protocol.TypeExecOutput, protocol.ExecData{Session: req.Session, Data: []byte("Demo mode has no real containers, so there is no shell to open.\r\n")})
			reply(protocol.TypeExecExit, protocol.ExecExit{Session: req.Session, Code: 0})
		}()
	}
	return nil
}

func (l *link) container(dockerID string) (fakeContainer, bool) {
	for _, c := range l.p.containers {
		if fmt.Sprintf("%x", fnv64(l.p.id+c.name)) == dockerID {
			return c, true
		}
	}
	return fakeContainer{}, false
}

func (l *link) stream(ctx context.Context, req protocol.LogsSubscribe, reply func(string, any)) {
	defer func() {
		l.mu.Lock()
		delete(l.subs, req.Sub)
		l.mu.Unlock()
	}()
	c, ok := l.container(req.DockerID)
	if !ok {
		reply(protocol.TypeLogsChunk, protocol.LogsChunk{Sub: req.Sub, End: true, Error: "no such container"})
		return
	}
	gen := newGenerator(l.p.name, c)
	now := time.Now()
	n := req.Tail
	if req.Since > 0 {
		n = min(int(now.Sub(time.UnixMilli(req.Since))/gen.every), 2000)
	}
	if c.state != "running" {
		n = min(n, 40)
	}
	var past []protocol.LogLine
	for i := n; i > 0; i-- {
		past = append(past, colored(gen.lines(now.Add(-time.Duration(i)*gen.every)))...)
	}
	if len(past) > 0 {
		reply(protocol.TypeLogsChunk, protocol.LogsChunk{Sub: req.Sub, Lines: past})
	}
	if c.state != "running" || !req.Follow {
		reply(protocol.TypeLogsChunk, protocol.LogsChunk{Sub: req.Sub, Lines: []protocol.LogLine{}, End: true})
		return
	}
	for {
		wait := time.Duration(float64(gen.every) * (0.4 + rand.Float64()*1.2))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		reply(protocol.TypeLogsChunk, protocol.LogsChunk{Sub: req.Sub, Lines: colored(gen.lines(time.Now()))})
	}
}

// generator makes plausible log lines for a container.
type generator struct {
	kind  string
	every time.Duration
	r     *rand.Rand
	n     int
}

func newGenerator(host string, c fakeContainer) *generator {
	kind := c.name
	switch {
	case strings.Contains(c.image, "postgres"):
		kind = "postgres"
	case strings.Contains(c.image, "redis"):
		kind = "redis"
	case strings.Contains(c.image, "caddy"), strings.Contains(c.image, "traefik"):
		kind = "proxy"
	case strings.Contains(c.image, "linuxserver"), strings.Contains(c.image, "jellyfin"):
		kind = "arr"
	}
	every := 3 * time.Second
	switch kind {
	case "api":
		every = 700 * time.Millisecond
	case "proxy":
		every = 1500 * time.Millisecond
	case "postgres", "redis":
		every = 8 * time.Second
	}
	return &generator{kind: kind, every: every, r: rand.New(rand.NewPCG(fnv64(host+c.name), uint64(time.Now().UnixNano())))}
}

var demoLevels = regexp.MustCompile(`\[(INF|WRN|DBG|ERR)\]`)

// colored paints the level the way Serilog's console does.
func colored(lines []protocol.LogLine) []protocol.LogLine {
	paint := map[string]string{"[INF]": "36", "[WRN]": "33;1", "[DBG]": "90", "[ERR]": "31;1"}
	for i, l := range lines {
		if c := demoLevels.ReplaceAllStringFunc(l.Msg, func(m string) string { return "\x1b[" + paint[m] + "m" + m + "\x1b[0m" }); c != l.Msg {
			lines[i].Color = c
		}
	}
	return lines
}

func pick[T any](g *generator, opts ...T) T { return opts[g.r.IntN(len(opts))] }

func (g *generator) lines(t time.Time) []protocol.LogLine {
	g.n++
	ts := t.UnixMilli()
	one := func(msg string) []protocol.LogLine { return []protocol.LogLine{{TS: ts, Stream: "out", Msg: msg}} }
	switch g.kind {
	case "api":
		x := g.r.IntN(100)
		switch {
		case x < 55:
			return one(fmt.Sprintf("INFO  %s %s %d %dms", pick(g, "GET", "GET", "GET", "POST"), pick(g, "/v1/photos?page=3", "/v1/albums", "/v1/search?q=beach", "/v1/upload", "/v1/assets/thumb/8812"), pick(g, 200, 200, 200, 201, 304), 8+g.r.IntN(400)))
		case x < 68:
			return one(fmt.Sprintf("DEBUG cache %s key=thumb:%d size=%.1fMB", pick(g, "miss", "hit", "hit"), 1000+g.r.IntN(9000), g.r.Float64()*3))
		case x < 80:
			heap := 1.6 + g.r.Float64()*0.38
			return one(fmt.Sprintf("WARN  heap usage %.2f GB / 2.00 GB (%.0f%%)", heap, heap/2*100))
		case x < 86:
			return one(fmt.Sprintf(`{"level":"info","event":"job.%s","job":"thumbnails","batch":%d}`, pick(g, "start", "resume", "done"), 500))
		case x < 91:
			return one(fmt.Sprintf("WARN  slow query %.1fs: SELECT * FROM assets WHERE owner_id = $1", 1+g.r.Float64()*2))
		case x < 95:
			return one("ERROR request timeout after 30000ms: GET " + pick(g, "/v1/photos?page=4", "/v1/albums"))
		case x < 98:
			return []protocol.LogLine{
				{TS: ts, Stream: "err", Msg: "ERROR FATAL: JavaScript heap out of memory"},
				{TS: ts + 1, Stream: "err", Msg: "    at Thumbnailer.render (src/jobs/thumbs.ts:88:17)"},
				{TS: ts + 1, Stream: "err", Msg: "    at async Promise.all (index 212)"},
				{TS: ts + 1, Stream: "err", Msg: "    at async Worker.run (src/jobs/worker.ts:41:5)"},
			}
		default:
			return []protocol.LogLine{
				{TS: ts, Stream: "err", Msg: "ERROR container killed: exit code 137 (OOMKilled)"},
				{TS: ts + 4000, Stream: "out", Msg: "INFO  api v1.8.0 starting (node 22.11, pid 1)"},
				{TS: ts + 4600, Stream: "out", Msg: "INFO  connected to postgres at postgres:5432"},
				{TS: ts + 4900, Stream: "out", Msg: "INFO  listening on :8080"},
			}
		}
	case "postgres":
		x := g.r.IntN(20)
		switch {
		case x < 12:
			return one(t.UTC().Format("2006-01-02 15:04:05.000 UTC") + " [28] LOG:  checkpoint starting: time")
		case x < 18:
			return one(t.UTC().Format("2006-01-02 15:04:05.000 UTC") + fmt.Sprintf(" [28] LOG:  checkpoint complete: wrote %d buffers (%.1f%%)", 10+g.r.IntN(900), g.r.Float64()*5))
		default:
			return one(t.UTC().Format("2006-01-02 15:04:05.000 UTC") + " [412] ERROR:  duplicate key value violates unique constraint \"assets_checksum_key\"")
		}
	case "redis":
		return one(fmt.Sprintf("1:M %s * %d changes in 300 seconds. Saving...", t.UTC().Format("02 Jan 2006 15:04:05.000"), 1+g.r.IntN(200)))
	case "proxy":
		status := pick(g, 200, 200, 200, 200, 304, 404, 502)
		lvl := "info"
		if status == 502 {
			lvl = "error"
		}
		return one(fmt.Sprintf(`{"level":"%s","ts":%.3f,"logger":"http.log.access","msg":"handled request","request":{"method":"GET","host":"%s","uri":"%s"},"duration":%.4f,"status":%d}`,
			lvl, float64(ts)/1000, pick(g, "photos.home.lan", "cloud.home.lan", "git.home.lan"), pick(g, "/", "/api/v1/status", "/assets/app.js", "/favicon.ico"), g.r.Float64()/10, status))
	case "arr":
		return one(fmt.Sprintf("[%s] [%s] %s", t.Format("15:04:05"), pick(g, "INF", "INF", "INF", "DBG", "WRN"), pick(g, "RssSyncService: RSS Sync Completed. Reports found: 42", "DownloadDecisionMaker: Processing 42 releases", "Housekeeping: Running housekeeping tasks", "ImportListSyncService: Import List Sync completed")))
	}
	x := g.r.IntN(30)
	switch {
	case x < 22:
		return one(fmt.Sprintf("level=info msg=%q", pick(g, "worker heartbeat ok", "scheduled task finished in 120ms", "health check passed", "config reloaded")))
	case x < 28:
		return one(fmt.Sprintf("DEBUG %s", pick(g, "cache refreshed", "polling for updates", "connection pool size=4")))
	default:
		return one(fmt.Sprintf("WARN %s", pick(g, "retrying request (attempt 2/5)", "response took longer than 2s")))
	}
}

// backfillLogs stores a week of history for a few nas-01 containers, so
// stored search and "jump to time" have something to find.
func (d *Demo) backfillLogs(ctx context.Context, ls *logstore.Store, p *profile, now time.Time) error {
	if ls == nil {
		return nil
	}
	for _, c := range p.containers {
		if c.name != "api" && c.name != "postgres" && c.name != "caddy" {
			continue
		}
		id := d.st.ContainerIDByName(ctx, p.id, c.name)
		if id == 0 {
			continue
		}
		g := newGenerator(p.name, c)
		var batch []logstore.Line
		// Start of the oldest day that the default 7-day retention keeps.
		start := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -6)
		for t := start; t.Before(now.Add(-time.Hour)); t = t.Add(time.Duration(40+g.r.IntN(40)) * time.Second) {
			for _, l := range g.lines(t) {
				batch = append(batch, logstore.Line{ContainerID: id, TS: l.TS, Stream: l.Stream, Msg: l.Msg})
			}
		}
		for i := range batch {
			batch[i].Level = logparse.Detect(batch[i].Stream, batch[i].Msg)
		}
		if _, err := ls.Append(ctx, batch); err != nil {
			return err
		}
	}
	return nil
}

var _ relay.Link = (*link)(nil)
