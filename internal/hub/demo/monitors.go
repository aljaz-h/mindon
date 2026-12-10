package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// fakeMonitor is a demo monitor: what it checks, and how it behaves.
type fakeMonitor struct {
	name, typ, group string
	tags             []string
	cfg              map[string]any
	system, ctr      string
	interval         int
	baseMS           float64 // typical latency
	uptime           float64 // fraction of past checks that pass
	downNow          string  // non-empty: failing right now with this message
	certDays         int     // days until certificate/domain expiry
}

func fakeMonitors() []fakeMonitor {
	return []fakeMonitor{
		{name: "Photos", typ: "http", group: "Home", tags: []string{"home"}, cfg: map[string]any{"url": "https://photos.example.com"},
			system: "demo-nas-01", ctr: "immich-server", interval: 60, baseMS: 84, uptime: 0.999, certDays: 61},
		{name: "Nextcloud", typ: "http", group: "Home", tags: []string{"home"}, cfg: map[string]any{"url": "https://cloud.example.com/status.php", "keyword": "installed"},
			system: "demo-nas-01", ctr: "nextcloud", interval: 60, baseMS: 212, uptime: 0.996, certDays: 61},
		{name: "API", typ: "http", group: "Public", tags: []string{"prod"}, cfg: map[string]any{"url": "https://api.example.com/health", "jsonPath": "status", "jsonExpected": "ok"},
			system: "demo-nas-01", ctr: "api", interval: 30, baseMS: 46, uptime: 0.981, downNow: "HTTP 502 Bad Gateway", certDays: 61},
		{name: "Vaultwarden", typ: "http", group: "Public", tags: []string{"prod"}, cfg: map[string]any{"url": "https://vault.example.com/alive"},
			system: "demo-vps-fra-1", ctr: "vaultwarden", interval: 60, baseMS: 31, uptime: 1, certDays: 21},
		{name: "Status page", typ: "http", group: "Public", cfg: map[string]any{"url": "https://umami.example.com/api/heartbeat"},
			system: "demo-vps-fra-1", ctr: "umami", interval: 120, baseMS: 58, uptime: 0.9995, certDays: 21},
		{name: "Jellyfin", typ: "docker", group: "Home", tags: []string{"media"}, cfg: map[string]any{},
			system: "demo-media-box", ctr: "jellyfin", interval: 60, uptime: 0.998},
		{name: "Postgres", typ: "tcp", group: "Infrastructure", cfg: map[string]any{"host": "192.168.1.20", "port": 5432},
			system: "demo-nas-01", ctr: "postgres", interval: 60, baseMS: 0.6, uptime: 0.9998},
		{name: "vps-fra-1", typ: "ping", group: "Infrastructure", cfg: map[string]any{"host": "49.12.0.18"},
			system: "demo-vps-fra-1", interval: 60, baseMS: 18, uptime: 0.9997},
		{name: "DNS example.com", typ: "dns", group: "Infrastructure", cfg: map[string]any{"host": "example.com", "recordType": "A", "resolver": "1.1.1.1", "expected": "93.184.215.14"},
			interval: 300, baseMS: 12, uptime: 1},
		{name: "vault.example.com certificate", typ: "ssl", group: "Certificates", cfg: map[string]any{"host": "vault.example.com", "port": 443, "expiryDays": 14},
			interval: 3600, baseMS: 40, uptime: 1, certDays: 21},
		{name: "example.com domain", typ: "domain", group: "Certificates", cfg: map[string]any{"host": "example.com", "expiryDays": 30},
			interval: 86400, baseMS: 300, uptime: 1, certDays: 243},
		{name: "Nightly backup", typ: "push", group: "Jobs", tags: []string{"backup"}, cfg: map[string]any{},
			system: "demo-nas-01", ctr: "restic-backup", interval: 86400, uptime: 0.97},
	}
}

func (f fakeMonitor) target() string {
	if u, ok := f.cfg["url"].(string); ok {
		return u
	}
	h, _ := f.cfg["host"].(string)
	return h
}

// result is a deterministic check outcome at t.
func (f fakeMonitor) result(t time.Time) monitor.Result {
	slot := t.Unix() / int64(max(f.interval, 30))
	// Failures come in 10-minute outages, like real ones, rather than as
	// scattered single checks.
	hour := t.Unix() / 3600
	r := monitor.Result{OK: t.Minute() >= 10 || unit(f.name, hour) >= (1-f.uptime)*6}
	if f.certDays > 0 {
		r.CertExpires = time.Now().Add(time.Duration(f.certDays) * 24 * time.Hour).Truncate(time.Hour).UnixMilli()
	}
	if !r.OK {
		r.Msg = pickMsg(f, slot)
		return r
	}
	if f.typ != "docker" && f.typ != "push" {
		lat := f.baseMS * (0.9 + 0.2*unit(f.name+"l", slot) + 0.25*math.Max(0, math.Sin(float64(t.Hour())/24*2*math.Pi)))
		lat = math.Round(lat*10) / 10
		r.LatencyMS = &lat
	}
	return r
}

// unit is noise mapped to [0, 1].
func unit(seed string, slot int64) float64 { return (noise(seed, slot) + 1) / 2 }

func pickMsg(f fakeMonitor, slot int64) string {
	switch f.typ {
	case "http":
		return []string{"timed out after 10s", "HTTP 502 Bad Gateway", "HTTP 503 Service Unavailable"}[slot%3]
	case "tcp":
		return "connection refused"
	case "ping":
		return "no reply"
	case "docker":
		return "container is restarting"
	case "push":
		return "no push received in 1d"
	}
	return "check failed"
}

// FakeCheck answers checks for the demo monitors so demo mode never touches
// the network. Docker checks and anything unknown go to the real checker.
func FakeCheck(s monitor.Spec) (monitor.Result, bool) {
	for _, f := range fakeMonitors() {
		if f.typ != s.Type || f.typ == "docker" {
			continue
		}
		if f.target() != s.Config.URL && f.target() != s.Config.Host {
			continue
		}
		if f.downNow != "" {
			return monitor.Result{Msg: f.downNow}, true
		}
		r := f.result(time.Now())
		r.OK, r.Msg = true, "" // live demo checks stay green
		if r.LatencyMS == nil {
			v := f.baseMS
			r.LatencyMS = &v
		}
		return r, true
	}
	return monitor.Result{}, false
}

func (d *Demo) seedMonitors(ctx context.Context, now time.Time) error {
	ids := map[string]int64{}
	for _, f := range fakeMonitors() {
		cfg, _ := json.Marshal(f.cfg)
		m := store.Monitor{Name: f.name, Type: f.typ, Config: cfg, IntervalSec: f.interval, RetryIntervalSec: min(f.interval, 20), Retries: 3,
			TimeoutSec: 10, Enabled: true, Group: f.group, Tags: f.tags, SystemID: f.system, ContainerName: f.ctr, Status: store.MonitorPending,
			CreatedAt: now.Add(-95 * 24 * time.Hour).UnixMilli()}
		if f.typ == "push" {
			m.PushToken = "demo-nightly-backup"
		}
		saved, err := d.st.SaveMonitor(ctx, m)
		if err != nil {
			return fmt.Errorf("monitor %s: %w", f.name, err)
		}
		ids[f.name] = saved.ID
		if err := d.backfillMonitor(ctx, saved.ID, f, now); err != nil {
			return fmt.Errorf("monitor %s history: %w", f.name, err)
		}
	}

	// A channel to show in settings: disabled so the demo never sends.
	if d.Notifier != nil {
		enc, err := d.Notifier.Seal(notify.Config{WebhookURL: "https://discord.com/api/webhooks/0000/demo", Username: "Mindon"})
		if err != nil {
			return err
		}
		if _, err := d.st.SaveChannel(ctx, store.Channel{Name: "Team Discord", Type: "discord", ConfigEnc: enc, Enabled: false, IsDefault: true}); err != nil {
			return err
		}
	}
	apiDown := now.Add(-3 * time.Minute).UnixMilli()
	for _, n := range []store.Notification{
		{TS: now.Add(-26*time.Hour - 12*time.Minute).UnixMilli(), Channel: "Team Discord", MonitorID: ids["API"], Kind: "down", Title: "API is down", OK: true},
		{TS: now.Add(-26*time.Hour - 7*time.Minute).UnixMilli(), Channel: "Team Discord", MonitorID: ids["API"], Kind: "up", Title: "API is back up", OK: true},
		{TS: apiDown, Channel: "Team Discord", MonitorID: ids["API"], Kind: "down", Title: "API is down", OK: true},
	} {
		if err := d.st.AddNotification(ctx, n); err != nil {
			return err
		}
	}
	ref := fmt.Sprintf(`{"monitorId":%d}`, ids["API"])
	for _, e := range []store.Event{
		{TS: now.Add(-26*time.Hour - 12*time.Minute).UnixMilli(), SystemID: "demo-nas-01", Source: "monitor", Kind: "monitor.down", Severity: "bad", Text: "API is down: HTTP 502 Bad Gateway", Ref: ref},
		{TS: now.Add(-26*time.Hour - 7*time.Minute).UnixMilli(), SystemID: "demo-nas-01", Source: "monitor", Kind: "monitor.up", Severity: "ok", Text: "API is back up after 5m", Ref: ref},
		{TS: apiDown, SystemID: "demo-nas-01", Source: "monitor", Kind: "monitor.down", Severity: "bad", Text: "API is down: HTTP 502 Bad Gateway", Ref: ref},
	} {
		if _, err := d.st.AddEvent(ctx, e); err != nil {
			return err
		}
	}

	// The blog is being moved: a maintenance window covers it right now.
	if _, err := d.st.SaveMaintenance(ctx, store.Maintenance{Name: "Weekly backups", StartsAt: time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.Local).AddDate(0, 0, -int(now.Weekday())).UnixMilli(),
		EndsAt: time.Date(now.Year(), now.Month(), now.Day(), 3, 30, 0, 0, time.Local).AddDate(0, 0, -int(now.Weekday())).UnixMilli(), Recurrence: "weekly", Monitors: []int64{ids["Nextcloud"], ids["Photos"]}}); err != nil {
		return err
	}

	page, err := d.st.SaveStatusPage(ctx, store.StatusPage{Slug: "example", Title: "Example status", Description: "Live status of Example's public services.",
		Theme: "auto", Published: true, Groups: []store.StatusGroup{
			{Name: "Services", Monitors: []int64{ids["API"], ids["Vaultwarden"], ids["Status page"]}},
			{Name: "Home lab", Monitors: []int64{ids["Photos"], ids["Nextcloud"], ids["Jellyfin"]}},
		}})
	if err != nil {
		return err
	}
	if _, err := d.st.SaveStatusIncident(ctx, store.StatusIncident{PageID: page.ID, Title: "API returning errors", Status: "identified",
		Body: "The API container is running out of memory and restarting. We're raising its memory limit."}); err != nil {
		return err
	}
	_, err = d.st.SaveStatusIncident(ctx, store.StatusIncident{PageID: page.ID, Title: "Short API outage", Status: "resolved",
		Body: "A bad deploy took the API down for 5 minutes. Rolled back."})
	return err
}

// backfillMonitor writes 90 days of checks: raw for the last day, then
// aggregates only.
func (d *Demo) backfillMonitor(ctx context.Context, id int64, f fakeMonitor, now time.Time) error {
	step := time.Duration(max(f.interval, 300)) * time.Second
	if f.interval >= 3600 {
		step = time.Duration(f.interval) * time.Second
	}
	rawStep := time.Duration(f.interval) * time.Second
	rawSince := now.Add(-25 * time.Hour)
	var checks []store.CheckRecord
	var last monitor.Result
	var lastTS int64
	for t := now.Add(-90 * 24 * time.Hour); t.Before(now); {
		r := f.result(t)
		if f.downNow != "" && now.Sub(t) < 3*time.Minute {
			r = monitor.Result{Msg: f.downNow}
		}
		ts := t.Truncate(time.Second).UnixMilli()
		checks = append(checks, store.CheckRecord{TS: ts, OK: r.OK, LatencyMS: r.LatencyMS, Msg: r.Msg})
		last, lastTS = r, ts
		if t.Before(rawSince) {
			t = t.Add(step)
		} else {
			t = t.Add(rawStep)
		}
	}
	st := store.MonitorState{Status: store.MonitorUp, LastCheckAt: lastTS, LastChangeAt: now.Add(-26*time.Hour - 7*time.Minute).UnixMilli(),
		LastLatencyMS: last.LatencyMS, CertExpiresAt: last.CertExpires}
	if f.downNow != "" {
		st.Status, st.FailCount, st.Notified, st.LastMsg, st.LastChangeAt, st.LastLatencyMS = store.MonitorDown, 6, "down", f.downNow, now.Add(-3*time.Minute).UnixMilli(), nil
	} else if !last.OK {
		// Keep the demo calm: the newest check passes.
		var lat *float64
		if f.typ != "docker" && f.typ != "push" {
			v := f.baseMS
			lat = &v
		}
		checks[len(checks)-1] = store.CheckRecord{TS: lastTS, OK: true, LatencyMS: lat}
		st.LastLatencyMS = lat
	}
	return d.st.BackfillMonitor(ctx, id, checks, rawSince.UnixMilli(), st)
}
