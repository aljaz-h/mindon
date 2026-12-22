// Package demo fills the hub with fake systems, containers, history and
// events so the UI can be developed and shown without real servers.
// It is only active when the hub runs with --demo / MINDON_DEMO=1.
package demo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"math"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/logstore"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
	"github.com/aljaz-h/mindon/internal/version"
)

// Demo credentials, shown on the sign-in page in demo mode.
const (
	AdminEmail    = "demo@mindon.local"
	AdminPassword = "mindon-demo"
)

const gb = 1 << 30
const mb = 1 << 20

type fakeContainer struct {
	name, image string
	cpu         float64 // average percent
	memMB       float64
	limitMB     float64
	state       string
	restarts    int
	startedAgo  time.Duration
	net         float64 // bytes/s
	labels      map[string]string
}

type profile struct {
	id, name, tags     string
	cpuModel, os, kern string
	cores              int
	ramGB              float64
	ip                 string
	upDays             float64
	cpu, mem, disk     float64 // base fractions/percent
	diskGB             float64
	rx, tx             float64 // MB/s
	temp               float64 // 0 = no sensor
	memClimb           bool    // memory climbs over the last 30 minutes
	containers         []fakeContainer
	started            time.Time
}

func run(name, image string, cpu, memMB float64) fakeContainer {
	return fakeContainer{name: name, image: image, cpu: cpu, memMB: memMB, state: "running", startedAgo: 31 * 24 * time.Hour, net: 20e3}
}

func profiles() []*profile {
	api := run("api", "ghcr.io/me/api:1.8.0", 62, 1945)
	api.limitMB, api.restarts, api.startedAgo, api.net = 2048, 3, 40*time.Second, 1.2e6
	immich := run("immich-server", "ghcr.io/immich-app/immich-server:v1.124", 9, 3400)
	immich.startedAgo, immich.net = 34*time.Minute, 0.4e6
	oldWiki := run("old-wiki", "lscr.io/linuxserver/bookstack:24.10", 0, 0)
	oldWiki.state = "exited"
	blog := run("blog", "ghost:5-alpine", 0, 0)
	blog.state = "exited"
	// Labelled for Traefik and Homepage, so the start page has suggestions.
	ntfy := run("ntfy", "binwiederhier/ntfy:v2", 0.2, 25)
	ntfy.labels = map[string]string{"traefik.enable": "true", "traefik.http.routers.ntfy.rule": "Host(`ntfy.example.com`)"}
	headscale := run("headscale", "headscale/headscale:0.23", 0.3, 40)
	headscale.labels = map[string]string{"traefik.http.routers.headscale.rule": "Host(`vpn.example.com`)"}
	umami := run("umami", "ghcr.io/umami-software/umami:postgresql-latest", 0.8, 190)
	umami.labels = map[string]string{"homepage.name": "Umami", "homepage.href": "https://stats.example.com", "homepage.description": "Website analytics", "homepage.group": "Public", "homepage.icon": "umami.png"}
	return []*profile{
		{id: "demo-nas-01", name: "nas-01", tags: "home, storage", cpuModel: "Intel N100", os: "Debian GNU/Linux 12 (bookworm)", kern: "6.1.0-28-amd64",
			cores: 4, ramGB: 16, ip: "192.168.1.20", upDays: 31, cpu: 41, mem: 0.80, disk: 0.72, diskGB: 3700, rx: 4.1, tx: 0.8, temp: 54, memClimb: true,
			containers: []fakeContainer{api, immich, run("postgres", "postgres:16-alpine", 4, 1100), run("nextcloud", "nextcloud:30-apache", 2, 640),
				run("caddy", "caddy:2.8", 1, 48), run("redis", "redis:7-alpine", 1, 35), run("immich-ml", "ghcr.io/immich-app/immich-machine-learning:v1.124", 3, 1300),
				run("paperless", "ghcr.io/paperless-ngx/paperless-ngx:2.13", 1, 520), run("syncthing", "syncthing/syncthing:1.28", 1, 90),
				run("homeassistant", "ghcr.io/home-assistant/home-assistant:2024.12", 3, 480), run("mosquitto", "eclipse-mosquitto:2", 0.2, 8),
				run("zigbee2mqtt", "koenkk/zigbee2mqtt:1.42", 0.5, 120), run("gitea", "gitea/gitea:1.22", 0.4, 180), run("adguard", "adguard/adguardhome:v0.107", 0.6, 70),
				run("watchtower", "containrrr/watchtower:1.7", 0.1, 15), run("restic-backup", "restic/restic:0.17", 0.1, 25), run("vaultwarden-backup", "bruceforce/vaultwarden-backup:latest", 0.1, 12), oldWiki}},
		{id: "demo-media-box", name: "media-box", tags: "home, media", cpuModel: "AMD Ryzen 5 5600G", os: "Ubuntu 24.04.1 LTS", kern: "6.8.0-49-generic",
			cores: 12, ramGB: 32, ip: "192.168.1.30", upDays: 12, cpu: 67, mem: 0.52, disk: 0.88, diskGB: 16000, rx: 22, tx: 9.4, temp: 61,
			containers: []fakeContainer{run("jellyfin", "jellyfin/jellyfin:10.10", 38, 1800), run("sonarr", "lscr.io/linuxserver/sonarr:4", 3, 310),
				run("radarr", "lscr.io/linuxserver/radarr:5", 2, 290), run("qbittorrent", "lscr.io/linuxserver/qbittorrent:5", 12, 900),
				run("prowlarr", "lscr.io/linuxserver/prowlarr:1", 1, 180), run("bazarr", "lscr.io/linuxserver/bazarr:1", 1, 220),
				run("jellyseerr", "fallenbagel/jellyseerr:2", 1, 260), run("recyclarr", "ghcr.io/recyclarr/recyclarr:7", 0.1, 40), run("homepage", "ghcr.io/gethomepage/homepage:v0.9", 0.5, 110)}},
		{id: "demo-vps-fra-1", name: "vps-fra-1", tags: "cloud", cpuModel: "AMD EPYC-Milan Processor", os: "Debian GNU/Linux 12 (bookworm)", kern: "6.1.0-27-cloud-amd64",
			cores: 2, ramGB: 4, ip: "49.12.0.18", upDays: 94, cpu: 12, mem: 0.38, disk: 0.29, diskGB: 80, rx: 0.6, tx: 1.2,
			containers: []fakeContainer{run("traefik", "traefik:v3.2", 1, 60), run("vaultwarden", "vaultwarden/server:1.32", 0.1, 30), blog,
				ntfy, headscale, umami, run("umami-db", "postgres:16-alpine", 0.5, 120)}},
		{id: "demo-pi-garage", name: "pi-garage", tags: "home, iot", cpuModel: "Cortex-A76 (Raspberry Pi 5)", os: "Debian GNU/Linux 12 (bookworm)", kern: "6.6.51+rpt-rpi-2712",
			cores: 4, ramGB: 8, ip: "192.168.1.41", upDays: 8, cpu: 23, mem: 0.61, disk: 0.44, diskGB: 120, rx: 0.1, tx: 0.1, temp: 71,
			containers: []fakeContainer{run("pihole", "pihole/pihole:2024.07", 2, 90), run("esphome", "ghcr.io/esphome/esphome:2024.12", 3, 160),
				run("node-red", "nodered/node-red:4.0", 2, 140), run("frigate", "ghcr.io/blakeblackshear/frigate:0.14", 14, 900)}},
		{id: "demo-gpu-node", name: "gpu-node", tags: "lab, ai", cpuModel: "AMD Ryzen 9 7900", os: "Ubuntu 24.04.1 LTS", kern: "6.8.0-49-generic",
			cores: 24, ramGB: 64, ip: "192.168.1.50", upDays: 3, cpu: 8, mem: 0.31, disk: 0.57, diskGB: 2000, rx: 0.3, tx: 0.2, temp: 48,
			containers: []fakeContainer{run("ollama", "ollama/ollama:0.5", 4, 9800), run("open-webui", "ghcr.io/open-webui/open-webui:main", 1, 700),
				run("comfyui", "ghcr.io/ai-dock/comfyui:latest", 2, 4100), run("whisper", "onerahmet/openai-whisper-asr-webservice:latest", 0.5, 1200), run("dcgm-exporter", "nvidia/dcgm-exporter:3.3", 0.3, 60)}},
	}
}

// isUpdated reports whether a demo container was "pulled and recreated".
func (d *Demo) isUpdated(system, name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.updated[system+"/"+name]
}

func (d *Demo) markUpdated(system, name string) {
	d.mu.Lock()
	d.updated[system+"/"+name] = true
	d.mu.Unlock()
}

// Demo runs fake agents.
type Demo struct {
	st    *store.Store
	in    *ingest.Service
	relay *relay.Relay
	ls    *logstore.Store
	log   *slog.Logger
	// Notifier seals the demo's notification channel; optional.
	Notifier *notify.Notifier

	mu      sync.Mutex
	ctx     context.Context
	running map[string]bool
	updated map[string]bool // system/container recreated from a newer image
}

// New creates the demo seeder. rl and ls may be nil (no fake logs).
func New(st *store.Store, in *ingest.Service, rl *relay.Relay, ls *logstore.Store, log *slog.Logger) *Demo {
	return &Demo{st: st, in: in, relay: rl, ls: ls, log: log, running: map[string]bool{}, updated: map[string]bool{}}
}

// Start seeds the database on first run and starts a fake agent per demo
// system. It returns immediately; agents stop when ctx ends.
func (d *Demo) Start(ctx context.Context) error {
	d.mu.Lock()
	d.ctx = ctx
	d.mu.Unlock()
	ps := profiles()
	if _, err := d.st.GetKV(ctx, "demo_seeded"); errors.Is(err, store.ErrNotFound) {
		if err := d.seed(ctx, ps); err != nil {
			return fmt.Errorf("seed demo: %w", err)
		}
	}
	if _, err := d.st.GetKV(ctx, "demo_monitors_seeded"); errors.Is(err, store.ErrNotFound) {
		if err := d.seedMonitors(ctx, time.Now()); err != nil {
			return fmt.Errorf("seed demo monitors: %w", err)
		}
		if err := d.st.SetKV(ctx, "demo_monitors_seeded", "1"); err != nil {
			return err
		}
	}
	if err := d.seedStart(ctx); err != nil {
		return fmt.Errorf("seed demo start page: %w", err)
	}
	for _, p := range ps {
		if _, err := d.st.System(ctx, p.id); err == nil {
			d.startAgent(p)
		}
	}
	d.replayCrash(ctx, time.Now())
	return nil
}

// replayCrash records a fresh OOM kill of nas-01's api container, so the
// demo always has a recent incident to look at: the API monitor fails, the
// container rules fire, and the correlator finds the memory limit.
func (d *Demo) replayCrash(ctx context.Context, now time.Time) {
	const sys = "demo-nas-01"
	recent, _ := d.st.Events(ctx, store.EventFilter{SystemID: sys, Kind: "container.oom", Since: now.Add(-15 * time.Minute).UnixMilli()}, 1)
	if len(recent) > 0 {
		return
	}
	cid := d.st.ContainerIDByName(ctx, sys, "api")
	at := func(back time.Duration) int64 { return now.Add(-back).UnixMilli() }
	for _, e := range []store.Event{
		{TS: at(25 * time.Second), Source: "container", Kind: "container.oom", Severity: "bad", Text: "Container api ran out of memory (OOMKilled)"},
		{TS: at(24 * time.Second), Source: "container", Kind: "container.die", Severity: "bad", Text: "Container api exited (code 137)"},
		{TS: at(20 * time.Second), Source: "container", Kind: "container.restart", Severity: "warn", Text: "Container api restarted"},
	} {
		e.SystemID, e.ContainerID = sys, cid
		d.in.AddEvent(ctx, e)
	}
}

func (d *Demo) seed(ctx context.Context, ps []*profile) error {
	start := time.Now()
	if n, _ := d.st.CountUsers(ctx); n == 0 {
		hash, err := auth.HashPassword(AdminPassword)
		if err != nil {
			return err
		}
		if _, err := d.st.CreateFirstAdmin(ctx, AdminEmail, AdminEmail, "Demo", hash); err != nil {
			return err
		}
	}
	now := time.Now()
	for _, p := range ps {
		if err := d.st.CreateSystem(ctx, store.System{ID: p.id, Name: p.name, Tags: p.tags, Status: "pending", CreatedAt: now.Add(-40 * 24 * time.Hour).UnixMilli()}); err != nil {
			return err
		}
		if err := d.st.UpdateSystemInfo(ctx, p.id, p.hello()); err != nil {
			return err
		}
		if err := d.backfill(ctx, p, now); err != nil {
			return err
		}
		if err := d.backfillDetail(ctx, p, now); err != nil {
			return err
		}
		ids, err := d.st.SaveContainerMetrics(ctx, p.id, now.UnixMilli(), p.serverShare(p.containerSample(now, nil)))
		if err != nil {
			return err
		}
		if err := d.backfillContainers(ctx, p, ids, now); err != nil {
			return err
		}
		if p.name == "nas-01" {
			on := true
			if err := d.st.UpdateSystemSettings(ctx, p.id, store.SystemSettings{ActionsEnabled: &on, LogStorage: &on}); err != nil {
				return err
			}
			if err := d.backfillLogs(ctx, d.ls, p, now); err != nil {
				return err
			}
		}
	}
	if _, err := d.st.SaveLogAlert(ctx, store.LogAlert{Name: "API out of memory", SystemID: "demo-nas-01", ContainerName: "api", Pattern: "OOM|killed",
		Threshold: 3, WindowSec: 300, CooldownSec: 1800, Enabled: true}); err != nil {
		return err
	}
	upto := strconv.FormatInt(now.Truncate(time.Minute).UnixMilli(), 10)
	_ = d.st.SetKV(ctx, "rollup_1m", upto)
	_ = d.st.SetKV(ctx, "rollup_1h", strconv.FormatInt(now.Truncate(time.Hour).UnixMilli(), 10))

	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	events := []store.Event{
		{TS: ago(11*time.Hour + 30*time.Minute), SystemID: "demo-nas-01", Source: "container", Kind: "container.die", Severity: "info", Text: "Container restic-backup stopped"},
		{TS: ago(2*time.Hour + 31*time.Minute), SystemID: "demo-pi-garage", Source: "agent", Kind: "agent.disconnected", Severity: "warn", Text: "pi-garage agent disconnected"},
		{TS: ago(2*time.Hour + 22*time.Minute), SystemID: "demo-pi-garage", Source: "agent", Kind: "agent.connected", Severity: "ok", Text: "pi-garage agent reconnected"},
		{TS: ago(34 * time.Minute), SystemID: "demo-nas-01", Source: "container", Kind: "container.create", Severity: "info", Text: "Container immich-server created from ghcr.io/immich-app/immich-server:v1.124"},
		{TS: ago(4 * time.Minute), SystemID: "demo-nas-01", Source: "container", Kind: "container.oom", Severity: "bad", Text: "Container api ran out of memory (OOMKilled)"},
		{TS: ago(4*time.Minute - time.Second), SystemID: "demo-nas-01", Source: "container", Kind: "container.die", Severity: "bad", Text: "Container api exited (code 137)"},
		{TS: ago(3 * time.Minute), SystemID: "demo-nas-01", Source: "container", Kind: "container.restart", Severity: "warn", Text: "Container api restarted"},
		{TS: ago(40 * time.Second), SystemID: "demo-nas-01", Source: "container", Kind: "container.oom", Severity: "bad", Text: "Container api ran out of memory (OOMKilled)"},
	}
	for _, e := range events {
		if _, err := d.st.AddEvent(ctx, e); err != nil {
			return err
		}
	}
	d.log.Info("demo data seeded", "took", time.Since(start).Round(time.Millisecond))
	return d.st.SetKV(ctx, "demo_seeded", "1")
}

func (p *profile) hello() protocol.Hello {
	return protocol.Hello{AgentVersion: version.Version, ProtocolMajor: version.ProtocolMajor,
		Features: []string{protocol.FeatureLogs, protocol.FeatureActions, protocol.FeatureExec}, SystemInfo: protocol.SystemInfo{
			Hostname: p.name, OS: p.os, Kernel: p.kern, Arch: "amd64", CPUModel: p.cpuModel, Cores: p.cores,
			RAMBytes: uint64(p.ramGB * gb), IP: p.ip, BootTime: time.Now().Add(-time.Duration(p.upDays*24) * time.Hour).Unix(), HasDocker: true,
			DockerVersion: "27.3.1",
		}}
}

// noise returns a deterministic value in [-1, 1] for a seed and time slot,
// so backfilled history and live samples look alike.
func noise(seed string, slot int64) float64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(seed))
	_, _ = h.Write([]byte(strconv.FormatInt(slot, 10)))
	return float64(h.Sum64()%20001)/10000 - 1
}

// wave is a smooth daily pattern plus short-term wiggle.
func wave(seed string, t time.Time, amp float64) float64 {
	s := float64(t.Unix())
	ph := float64(len(seed))
	day := math.Sin(2*math.Pi*s/86400 + ph)
	short := math.Sin(2*math.Pi*s/1800+ph*1.7) * 0.5
	return amp * (0.6*day + 0.4*short + 0.35*noise(seed, t.Unix()/30))
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func (p *profile) sample(t, now time.Time) protocol.HostMetrics {
	ram := p.ramGB * gb
	mem := clamp(p.mem+wave(p.id+"m", t, 0.03), 0.05, 0.99)
	if p.memClimb {
		if age := now.Sub(t); age < 30*time.Minute {
			mem = clamp(mem+(0.98-mem)*(1-age.Minutes()/30), 0, 0.985)
		}
	}
	m := protocol.HostMetrics{
		CPU:       clamp(p.cpu+wave(p.id+"c", t, p.cpu*0.45+4), 0.5, 100),
		MemUsed:   uint64(mem * ram),
		MemTotal:  uint64(ram),
		MemCache:  uint64(clamp(1-mem-0.08, 0, 1) * ram * (0.7 + wave(p.id+"mc", t, 0.05))),
		SwapTotal: 2 * gb,
		SwapUsed:  uint64(gb / 10),
		DiskRead:  math.Max(0, (p.rx*2+15)*mb*(1+wave(p.id+"dr", t, 0.6))),
		DiskWrite: math.Max(0, (p.tx*2+8)*mb*(1+wave(p.id+"dw", t, 0.6))),
		NetRx:     math.Max(0, p.rx*mb*(1+wave(p.id+"rx", t, 0.5))),
		NetTx:     math.Max(0, p.tx*mb*(1+wave(p.id+"tx", t, 0.5))),
		Load1:     p.cpu / 100 * float64(p.cores),
		Uptime:    uint64(p.upDays*86400) + uint64(time.Since(p.started).Seconds()),
		Disks: []protocol.DiskUsage{{Device: "/dev/sda1", Mount: "/", FSType: "ext4",
			Total: uint64(p.diskGB * gb), Used: uint64(clamp(p.disk+wave(p.id+"d", t, 0.002), 0, 1) * p.diskGB * gb)}},
	}
	// The host is never less busy than its containers together.
	inContainers := 0.0
	for _, c := range p.containers {
		if c.state == "running" {
			inContainers += p.containerCPU(c, t)
		}
	}
	m.CPU = clamp(math.Max(m.CPU, inContainers/float64(max(p.cores, 1))+3), 0.5, 100)
	m.GPUs, m.DiskHealth = p.gpus(t), p.diskHealth(t)
	m.Load5, m.Load15 = m.Load1*0.9, m.Load1*0.8
	if p.temp > 0 {
		v := p.temp + wave(p.id+"t", t, 5)
		m.TempMax = &v
	}
	if p.diskGB >= 1000 {
		// Big boxes get a second filesystem for the per-filesystem charts.
		m.Disks = append(m.Disks, protocol.DiskUsage{Device: "/dev/sdb1", Mount: "/mnt/data", FSType: "ext4",
			Total: uint64(p.diskGB * 2 * gb), Used: uint64(clamp(0.61+wave(p.id+"d2", t, 0.003), 0, 1) * p.diskGB * 2 * gb)})
	}
	m.Detail = p.detail(t, m)
	g := func(n float64) int64 { return int64(n * gb) }
	m.Docker = &protocol.DockerDisk{Images: g(9.4), ImagesReclaimable: g(3.1), Containers: g(0.6), BuildCache: g(2.4), BuildCacheReclaimable: g(2.4), At: t.UnixMilli()}
	return m
}

// detail fakes the finer series an agent sends, consistent with the sample:
// CPU states that add up to 100, cores around the average, one disk, the
// filesystems and one interface with ever-growing totals.
func (p *profile) detail(t time.Time, m protocol.HostMetrics) map[string]float64 {
	d := map[string]float64{}
	busy := m.CPU
	steal := 0.0
	if p.name == "vps-fra-1" {
		steal = clamp(1.5+wave(p.id+"st", t, 1), 0, 5)
	}
	parts := map[string]float64{"user": 0.62, "system": 0.22, "iowait": 0.06, "softirq": 0.05, "irq": 0.02, "nice": 0.03}
	for k, f := range parts {
		d["cpu|"+k] = busy * f
	}
	d["cpu|steal"] = steal
	d["cpu|other"] = 0
	d["cpu|idle"] = math.Max(0, 100-busy-steal)
	for i := 0; i < min(p.cores, 16); i++ {
		// Work lands unevenly on cores, and not at the same moments.
		seed := fmt.Sprintf("%s-core%d", p.id, i)
		share := 1 + 0.55*math.Cos(float64(i)*2.4)
		d[fmt.Sprintf("core|%d", i)] = clamp(busy*share+wave(seed, t.Add(time.Duration(i)*11*time.Minute), 10), 0, 100)
	}
	for _, g := range m.GPUs {
		k := fmt.Sprintf("gpu|%d|", g.Index)
		d[k+"util"], d[k+"mem"], d[k+"temp"], d[k+"power"] = *g.Util, float64(g.MemUsed), *g.Temp, *g.Power
	}
	disk := "sda"
	io := m.DiskRead + m.DiskWrite
	d["disk|"+disk+"|read"] = m.DiskRead
	d["disk|"+disk+"|write"] = m.DiskWrite
	d["disk|"+disk+"|util"] = clamp(io/(180*mb)*100, 0, 100)
	d["disk|"+disk+"|rtime"] = m.DiskRead / (220 * mb) * 100
	d["disk|"+disk+"|wtime"] = m.DiskWrite / (90 * mb) * 100
	d["disk|"+disk+"|queue"] = io / (400 * mb)
	d["disk|"+disk+"|await"] = clamp(3+wave(p.id+"aw", t, 2), 0.5, 20)
	for _, fs := range m.Disks {
		d["fs|"+fs.Mount+"|used"] = float64(fs.Used)
		d["fs|"+fs.Mount+"|total"] = float64(fs.Total)
	}
	since := float64(t.Unix() - 1_780_000_000)
	d["net|eth0|rx"] = m.NetRx
	d["net|eth0|tx"] = m.NetTx
	d["net|eth0|rxTotal"] = 4e11 + since*p.rx*mb
	d["net|eth0|txTotal"] = 1e11 + since*p.tx*mb
	return d
}

// serverShare turns CPU into a share of the server, as ingest does, for
// the one sample written straight to the store.
func (p *profile) serverShare(m protocol.ContainerMetrics) protocol.ContainerMetrics {
	for i := range m.Containers {
		m.Containers[i].CPU /= float64(max(p.cores, 1))
	}
	return m
}

// containerCPU is a container's CPU as Docker counts it (100 = one core).
func (p *profile) containerCPU(c fakeContainer, t time.Time) float64 {
	return clamp(c.cpu*(1+wave(p.id+c.name, t, 0.4)), 0, 400)
}

func (p *profile) containerSample(t time.Time, updated func(system, name string) bool) protocol.ContainerMetrics {
	out := protocol.ContainerMetrics{}
	for _, c := range p.containers {
		st := protocol.ContainerStat{
			DockerID: fmt.Sprintf("%x", fnv64(p.id+c.name)), Name: c.name, Image: c.image, State: c.state,
			RestartCount: c.restarts, Created: time.Now().Add(-40 * 24 * time.Hour).Unix(),
			Labels: map[string]string{}, ImageRef: c.image,
		}
		if project := demoStacks[c.name]; project != "" {
			st.Labels["com.docker.compose.project"] = project
		}
		st.ImageID, st.RepoDigests, st.ImageVersion = imageFields(c.image, updated != nil && updated(p.id, c.name))
		for k, v := range c.labels {
			st.Labels[k] = v
		}
		if c.state == "running" {
			started := time.Now().Add(-c.startedAgo)
			st.StartedAt = started.Unix()
			st.Status = "Up " + humanAgo(time.Since(started))
			st.CPU = p.containerCPU(c, t)
			st.Health, st.Ports = demoHealth[c.name], demoPorts[c.name]
			st.Mem = uint64(c.memMB * mb * (1 + wave(p.id+c.name+"m", t, 0.01)))
			if c.limitMB > 0 {
				st.MemLimit = uint64(c.limitMB * mb)
				st.Mem = min(st.Mem, st.MemLimit)
			} else {
				st.MemLimit = uint64(p.ramGB * gb)
			}
			st.NetRx = math.Max(0, c.net*(1+wave(p.id+c.name+"n", t, 0.5)))
			st.NetTx = st.NetRx * 0.4
			st.BlkRead, st.BlkWrite = st.NetRx*0.2, st.NetRx*0.1
		} else {
			st.Status = "Exited (0) 3 days ago"
		}
		out.Containers = append(out.Containers, st)
	}
	return out
}

func fnv64(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

func humanAgo(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

// backfill writes 30 days of history at the resolutions the hub keeps.
func (d *Demo) backfill(ctx context.Context, p *profile, now time.Time) error {
	p.started = now
	type level struct {
		table string
		step  time.Duration
		span  time.Duration
		max   bool
	}
	levels := []level{
		{"metrics_host_1h", time.Hour, 30 * 24 * time.Hour, true},
		{"metrics_host_1m", time.Minute, 7 * 24 * time.Hour, true},
		{"metrics_host_raw", 10 * time.Second, 24 * time.Hour, false},
	}
	return d.st.Tx(ctx, func(tx *sql.Tx) error {
		for _, lv := range levels {
			var q string
			if lv.max {
				q = `INSERT OR REPLACE INTO ` + lv.table + ` (system_id, ts, cpu, cpu_max, mem_used, mem_max, mem_total, swap, disk_read, disk_write, net_rx, net_tx, temp_max, disk_used, disk_total, mem_cache)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
			} else {
				q = `INSERT OR REPLACE INTO metrics_host_raw (system_id, ts, cpu, mem_used, mem_total, swap, disk_read, disk_write, net_rx, net_tx, temp_max, disk_used, disk_total, mem_cache)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
			}
			stmt, err := tx.PrepareContext(ctx, q)
			if err != nil {
				return err
			}
			for t := now.Add(-lv.span).Truncate(lv.step); t.Before(now); t = t.Add(lv.step) {
				m := p.sample(t, now)
				du, dt := int64(m.Disks[0].Used), int64(m.Disks[0].Total)
				if lv.max {
					_, err = stmt.ExecContext(ctx, p.id, t.UnixMilli(), m.CPU, math.Min(100, m.CPU*1.4), int64(m.MemUsed), int64(float64(m.MemUsed)*1.02), int64(m.MemTotal), int64(m.SwapUsed),
						m.DiskRead, m.DiskWrite, m.NetRx, m.NetTx, m.TempMax, du, dt, int64(m.MemCache))
				} else {
					_, err = stmt.ExecContext(ctx, p.id, t.UnixMilli(), m.CPU, int64(m.MemUsed), int64(m.MemTotal), int64(m.SwapUsed),
						m.DiskRead, m.DiskWrite, m.NetRx, m.NetTx, m.TempMax, du, dt, int64(m.MemCache))
				}
				if err != nil {
					stmt.Close()
					return err
				}
			}
			stmt.Close()
		}
		return nil
	})
}

// backfillDetail writes the detail series: a day of minutes, a month of hours.
func (d *Demo) backfillDetail(ctx context.Context, p *profile, now time.Time) error {
	for _, lv := range []struct {
		table string
		step  time.Duration
		span  time.Duration
	}{{"metrics_detail_1h", time.Hour, 30 * 24 * time.Hour}, {"metrics_detail_1m", time.Minute, 24 * time.Hour}} {
		err := d.st.Tx(ctx, func(tx *sql.Tx) error {
			stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO `+lv.table+` (system_id, key, ts, value) VALUES (?, ?, ?, ?)`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for t := now.Add(-lv.span).Truncate(lv.step); t.Before(now); t = t.Add(lv.step) {
				for k, v := range p.sample(t, now).Detail {
					if _, err := stmt.ExecContext(ctx, p.id, k, t.UnixMilli(), v); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// backfillContainers writes container history so the stacked per-container
// charts have something to show: 30 days hourly, 7 days every 10 minutes and
// the last day every minute (enough for every chart range, quick to write).
func (d *Demo) backfillContainers(ctx context.Context, p *profile, ids map[string]int64, now time.Time) error {
	levels := []struct {
		table string
		step  time.Duration
		span  time.Duration
	}{
		{"metrics_container_1h", time.Hour, 30 * 24 * time.Hour},
		{"metrics_container_1m", 10 * time.Minute, 7 * 24 * time.Hour},
		{"metrics_container_raw", time.Minute, 24 * time.Hour},
	}
	return d.st.Tx(ctx, func(tx *sql.Tx) error {
		for _, lv := range levels {
			q := `INSERT OR REPLACE INTO ` + lv.table + ` (container_id, ts, cpu, mem, mem_limit, net_rx, net_tx, blk_r, blk_w) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
			stmt, err := tx.PrepareContext(ctx, q)
			if err != nil {
				return err
			}
			for t := now.Add(-lv.span).Truncate(lv.step); t.Before(now); t = t.Add(lv.step) {
				for _, c := range p.containerSample(t, nil).Containers {
					id, ok := ids[c.Name]
					if !ok || c.State != "running" {
						continue
					}
					if _, err := stmt.ExecContext(ctx, id, t.UnixMilli(), c.CPU/float64(max(p.cores, 1)), int64(c.Mem), int64(c.MemLimit), c.NetRx, c.NetTx, c.BlkRead, c.BlkWrite); err != nil {
						stmt.Close()
						return err
					}
				}
			}
			stmt.Close()
		}
		return nil
	})
}

func (d *Demo) startAgent(p *profile) {
	d.mu.Lock()
	if d.running[p.id] || d.ctx == nil {
		d.mu.Unlock()
		return
	}
	d.running[p.id] = true
	ctx := d.ctx
	d.mu.Unlock()
	if p.started.IsZero() {
		p.started = time.Now()
	}
	go func() {
		_ = d.in.Hello(ctx, p.id, p.hello())
		d.attach(ctx, p)
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		for {
			now := time.Now()
			d.emit(ctx, p.id, protocol.TypeMetricsHost, p.sample(now, now))
			d.emit(ctx, p.id, protocol.TypeMetricsContainers, p.containerSample(now, d.isUpdated))
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

func (d *Demo) emit(ctx context.Context, systemID, typ string, payload any) {
	env, err := protocol.New(typ, payload)
	if err != nil {
		return
	}
	if err := d.in.Handle(ctx, systemID, env); err != nil && ctx.Err() == nil {
		d.log.Warn("demo ingest", "err", err)
	}
}

var newHardware = []struct {
	cpu   string
	cores int
	ram   float64
	os    string
}{
	{"Intel Core i5-8500T", 6, 16, "Debian GNU/Linux 12 (bookworm)"},
	{"AMD Ryzen 7 5700U", 16, 32, "Ubuntu 24.04.1 LTS"},
	{"Intel N100", 4, 16, "Fedora Linux 41 (Server Edition)"},
	{"Cortex-A76 (Raspberry Pi 5)", 4, 8, "Debian GNU/Linux 12 (bookworm)"},
}

var extraContainers = []fakeContainer{
	run("jellyfin", "jellyfin/jellyfin:10.10", 12, 900), run("plex", "plexinc/pms-docker:latest", 6, 700),
	run("audiobookshelf", "ghcr.io/advplyr/audiobookshelf:2", 1, 180), run("navidrome", "deluan/navidrome:0.53", 0.5, 90),
	run("immich-server", "ghcr.io/immich-app/immich-server:v1.124", 4, 1200), run("caddy", "caddy:2.8", 0.5, 40),
}

// SimulateConnect pretends an agent enrolled for a pending system, so the
// "Add server" flow can be tried without a second machine.
func (d *Demo) SimulateConnect(ctx context.Context, systemID string) error {
	sys, err := d.st.System(ctx, systemID)
	if err != nil {
		return fmt.Errorf("system not found")
	}
	if sys.Status != "pending" {
		return fmt.Errorf("system is not waiting for an agent")
	}
	if _, err := d.st.W.ExecContext(ctx, `UPDATE enrollment_tokens SET used_at = ? WHERE system_id = ?`, time.Now().UnixMilli(), systemID); err != nil {
		return err
	}
	hw := newHardware[rand.IntN(len(newHardware))]
	p := &profile{id: systemID, name: sys.Name, cpuModel: hw.cpu, os: hw.os, kern: "6.8.0-49-generic", cores: hw.cores, ramGB: hw.ram,
		ip: fmt.Sprintf("192.168.1.%d", 60+rand.IntN(100)), upDays: float64(1 + rand.IntN(60)), cpu: 5 + float64(rand.IntN(30)),
		mem: 0.2 + rand.Float64()*0.4, disk: 0.1 + rand.Float64()*0.6, diskGB: 1000, rx: rand.Float64() * 5, tx: rand.Float64() * 2, temp: 40 + float64(rand.IntN(20)), started: time.Now()}
	for _, c := range rand.Perm(len(extraContainers))[:2+rand.IntN(4)] {
		ct := extraContainers[c]
		p.containers = append(p.containers, ct)
	}
	d.startAgent(p)
	return nil
}

// demoStacks puts the fake containers in compose projects the way a real
// homelab would, so the Containers and Updates pages show their grouping.
// Containers not listed run on their own.
var demoStacks = map[string]string{
	"immich-server": "immich", "immich-ml": "immich", "postgres": "immich", "redis": "immich",
	"nextcloud": "nextcloud", "api": "api",
	"homeassistant": "home", "mosquitto": "home", "zigbee2mqtt": "home",
	"vaultwarden": "vaultwarden", "vaultwarden-backup": "vaultwarden",
	"jellyfin": "media", "jellyseerr": "media", "sonarr": "arr", "radarr": "arr", "prowlarr": "arr",
	"bazarr": "arr", "recyclarr": "arr", "qbittorrent": "arr",
	"traefik": "proxy", "umami": "umami", "umami-db": "umami", "blog": "blog",
	"ollama": "ai", "open-webui": "ai", "comfyui": "ai", "whisper": "ai",
	"esphome": "home", "node-red": "home", "frigate": "nvr",
}

// demoHealth and demoPorts give some containers a health check and
// published ports, as a real mix of images would.
var demoHealth = map[string]string{
	"immich-server": "healthy", "immich-ml": "healthy", "postgres": "healthy", "redis": "healthy",
	"vaultwarden": "healthy", "jellyfin": "healthy", "umami": "healthy", "open-webui": "healthy", "whisper": "starting",
}

var demoPorts = map[string][]string{
	"immich-server": {"2283:2283/tcp"}, "jellyfin": {"8096:8096/tcp"}, "qbittorrent": {"8080:8080/tcp", "6881:6881/tcp", "6881:6881/udp"},
	"traefik": {"80:80/tcp", "443:443/tcp", "8443:8443/tcp", "9100:9100/tcp"}, "pihole": {"53:53/udp", "8053:80/tcp"}, "ollama": {"11434:11434/tcp"},
}

func (p *profile) gpus(t time.Time) []protocol.GPU {
	if p.name != "gpu-node" {
		return nil
	}
	util := clamp(34+wave(p.id+"gpu", t, 40), 0, 100)
	temp, power := 41+util*0.32, 28+util*2.4
	return []protocol.GPU{{Index: 0, Name: "NVIDIA GeForce RTX 4070 SUPER", Util: &util, MemUsed: uint64((7.9 + wave(p.id+"vram", t, 0.8)) * gb), MemTotal: 12 * gb, Temp: &temp, Power: &power}}
}

func (p *profile) diskHealth(t time.Time) []protocol.DiskHealth {
	at := t.Truncate(30 * time.Minute).UnixMilli()
	n := func(v float64) *float64 { return &v }
	switch p.name {
	case "nas-01":
		return []protocol.DiskHealth{
			{Name: "nvme0", Type: "nvme", Model: "Samsung SSD 980 500GB", Serial: "DEMO-0001", Status: protocol.DiskOK, Temp: n(44), Wear: n(12), PowerOnHours: 11204, Written: 41e12, At: at},
			{Name: "sda", Type: "sata", Model: "WDC WD80EFZZ-68BTXN0", Serial: "DEMO-0002", Status: protocol.DiskOK, Temp: n(36), PowerOnHours: 21877, At: at},
			{Name: "sdb", Type: "sata", Model: "ST4000VN008-2DR166", Serial: "DEMO-0003", Status: protocol.DiskWarn, Reasons: []string{"16 reallocated sectors"}, Errors: 16, Temp: n(39), PowerOnHours: 48911, At: at},
			{Name: "sdc", Type: "sata", Model: "WDC WD80EFZZ-68BTXN0", Serial: "DEMO-0004", Status: protocol.DiskOK, Asleep: true, Temp: n(31), PowerOnHours: 21790, At: at - 7200_000},
		}
	case "gpu-node":
		return []protocol.DiskHealth{{Name: "nvme0", Type: "nvme", Model: "WD_BLACK SN850X 2TB", Serial: "DEMO-0005", Status: protocol.DiskOK, Temp: n(47), Wear: n(3), PowerOnHours: 3120, Written: 28e12, At: at}}
	}
	return nil
}
