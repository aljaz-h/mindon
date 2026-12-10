package rules

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/incidents"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// fakeAlerts records what the engine reports.
type fakeAlerts struct {
	firing   map[string]store.Alert
	fired    []incidents.Signal
	resolved []string
}

func (f *fakeAlerts) Firing(context.Context) (map[string]store.Alert, error) {
	out := map[string]store.Alert{}
	for k, v := range f.firing {
		out[k] = v
	}
	return out, nil
}
func (f *fakeAlerts) Fire(_ context.Context, s incidents.Signal) error {
	f.fired = append(f.fired, s)
	f.firing[s.Key()] = store.Alert{ID: int64(len(f.fired)), RuleID: s.RuleID, Subject: s.Subject, SystemID: s.SystemID, MonitorID: s.MonitorID, Text: s.Text}
	return nil
}
func (f *fakeAlerts) Resolve(_ context.Context, key string, _ incidents.Recovery) error {
	if _, ok := f.firing[key]; ok {
		f.resolved = append(f.resolved, key)
		delete(f.firing, key)
	}
	return nil
}

type rig struct {
	st     *store.Store
	e      *Engine
	a      *fakeAlerts
	now    time.Time
	snap   ingest.Snapshot
	online bool
}

func newRig(t *testing.T, rules ...store.AlertRule) (*rig, []store.AlertRule) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.CreateSystem(ctx, store.System{ID: "nas", Name: "nas-01", Status: "online"}); err != nil {
		t.Fatal(err)
	}
	var saved []store.AlertRule
	for _, r := range rules {
		x, err := st.SaveAlertRule(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		saved = append(saved, x)
	}
	g := &rig{st: st, a: &fakeAlerts{firing: map[string]store.Alert{}}, now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), online: true}
	g.e = New(st, g.a, func(string) ingest.Snapshot { return g.snap }, func(string) bool { return g.online }, slog.New(slog.DiscardHandler))
	g.e.Now = func() time.Time { return g.now }
	return g, saved
}

func (g *rig) host(mem float64) {
	g.snap.SystemID = "nas"
	g.snap.HostTS = g.now.UnixMilli()
	g.snap.Host = &protocol.HostMetrics{MemUsed: uint64(mem * 1e7), MemTotal: 1e9}
}

func (g *rig) tick(t *testing.T) {
	t.Helper()
	if err := g.e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestForDurationThenResolve(t *testing.T) {
	g, rs := newRig(t, store.AlertRule{Name: "mem", Scope: "system", Metric: "memory", Operator: ">", Threshold: 90, ForSec: 60, Severity: "warn", Enabled: true})
	g.host(95)
	g.tick(t)
	g.now = g.now.Add(30 * time.Second)
	g.host(96)
	g.tick(t)
	if len(g.a.fired) != 0 {
		t.Fatal("fired before the \"for\" duration")
	}
	// A dip resets the clock.
	g.now = g.now.Add(10 * time.Second)
	g.host(50)
	g.tick(t)
	g.now = g.now.Add(40 * time.Second)
	g.host(95)
	g.tick(t)
	if len(g.a.fired) != 0 {
		t.Fatal("dip did not reset the pending clock")
	}
	g.now = g.now.Add(61 * time.Second)
	g.host(97)
	g.tick(t)
	if len(g.a.fired) != 1 {
		t.Fatalf("want 1 fire, got %d", len(g.a.fired))
	}
	s := g.a.fired[0]
	if s.Subject != "system:nas" || s.Text != "Memory on nas-01 at 97%" || *s.Value != 97 {
		t.Fatalf("signal = %+v", s)
	}
	g.tick(t) // still firing: no second fire
	if len(g.a.fired) != 1 {
		t.Fatal("fired twice")
	}
	g.host(40)
	g.tick(t)
	if len(g.a.resolved) != 1 || g.a.resolved[0] != incidents.Key(rs[0].ID, "system:nas") {
		t.Fatalf("resolved = %v", g.a.resolved)
	}
}

func TestStaleDataKeepsState(t *testing.T) {
	g, _ := newRig(t, store.AlertRule{Name: "mem", Scope: "system", Metric: "memory", Operator: ">", Threshold: 90, Severity: "warn", Enabled: true})
	g.host(95)
	g.tick(t)
	g.now = g.now.Add(10 * time.Minute) // no new samples
	g.tick(t)
	if len(g.a.fired) != 1 || len(g.a.resolved) != 0 {
		t.Fatalf("stale data changed state: fired %d resolved %v", len(g.a.fired), g.a.resolved)
	}
}

func TestCrashNeedsToHaveRun(t *testing.T) {
	crash := store.AlertRule{Name: "crash", Scope: "container", Metric: "stopped", Operator: ">", Severity: "bad", Enabled: true}
	g, _ := newRig(t, crash)
	g.host(10)
	exited := ingest.LiveContainer{ContainerStat: protocol.ContainerStat{Name: "old", State: "exited", Status: "Exited (1) 3 weeks ago"}}
	g.snap.Containers = []ingest.LiveContainer{exited}
	g.tick(t)
	if len(g.a.fired) != 0 {
		t.Fatal("old exited container counted as a crash")
	}
	g.snap.Containers = []ingest.LiveContainer{{ContainerStat: protocol.ContainerStat{Name: "api", State: "running"}}}
	g.tick(t)
	g.snap.Containers = []ingest.LiveContainer{{ContainerStat: protocol.ContainerStat{Name: "api", State: "exited", Status: "Exited (137) 2 seconds ago"}}}
	g.tick(t)
	if len(g.a.fired) != 1 || g.a.fired[0].Text != "api was killed (exit code 137)" || g.a.fired[0].Severity != "bad" {
		t.Fatalf("fired = %+v", g.a.fired)
	}
	// A clean stop after a restart resolves it.
	g.snap.Containers = []ingest.LiveContainer{{ContainerStat: protocol.ContainerStat{Name: "api", State: "running"}}}
	g.tick(t)
	if len(g.a.resolved) != 1 {
		t.Fatal("not resolved when running again")
	}
	// Exit 0 or SIGTERM (143) is not a crash.
	g.snap.Containers = []ingest.LiveContainer{{ContainerStat: protocol.ContainerStat{Name: "api", State: "exited", Status: "Exited (143) now"}}}
	g.tick(t)
	if len(g.a.fired) != 1 {
		t.Fatal("docker stop counted as a crash")
	}
}

func TestDisabledRuleResolvesItsAlerts(t *testing.T) {
	g, rs := newRig(t, store.AlertRule{Name: "mem", Scope: "system", Metric: "memory", Operator: ">", Threshold: 90, Severity: "warn", Enabled: true})
	g.host(95)
	g.tick(t)
	r := rs[0]
	r.Enabled = false
	if _, err := g.st.SaveAlertRule(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	g.tick(t)
	if len(g.a.resolved) != 1 {
		t.Fatal("alert of a disabled rule kept firing")
	}
}

func TestMonitorAdoptionAndPause(t *testing.T) {
	g, _ := newRig(t)
	ctx := context.Background()
	m, err := g.st.SaveMonitor(ctx, store.Monitor{Name: "api", Type: "http", Config: []byte(`{}`), IntervalSec: 60, TimeoutSec: 5, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.st.RecordCheck(ctx, m.ID, store.CheckRecord{TS: g.now.UnixMilli(), Msg: "502"},
		store.MonitorState{Status: store.MonitorDown, Notified: store.MonitorDown, LastMsg: "502", LastChangeAt: g.now.Add(-time.Hour).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	g.tick(t)
	if len(g.a.fired) != 1 || !g.a.fired[0].Quiet || g.a.fired[0].MonitorID != m.ID {
		t.Fatalf("down monitor not adopted quietly: %+v", g.a.fired)
	}
	m.Enabled = false
	if _, err := g.st.SaveMonitor(ctx, m); err != nil {
		t.Fatal(err)
	}
	g.tick(t)
	if len(g.a.resolved) != 1 || g.a.resolved[0] != MonitorKey(m.ID) {
		t.Fatalf("paused monitor's alert not resolved: %v", g.a.resolved)
	}
}

func TestValidate(t *testing.T) {
	r := store.AlertRule{Scope: "container", Metric: "memory", Operator: "?", Severity: "x", MonitorID: 3}
	if err := Validate(&r); err != nil {
		t.Fatal(err)
	}
	if r.Name != "Memory (of its limit)" || r.Operator != ">" || r.Severity != "warn" || r.MonitorID != 0 {
		t.Fatalf("not normalised: %+v", r)
	}
	if err := Validate(&store.AlertRule{Scope: "monitor", Metric: "disk"}); err == nil {
		t.Fatal("accepted a disk rule on a monitor")
	}
}
