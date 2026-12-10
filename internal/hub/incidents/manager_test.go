package incidents

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

type sent struct {
	mu   sync.Mutex
	msgs []notify.Message
	def  []int64
}

func (s *sent) Dispatch(_ context.Context, _ []int64, _ int64, m notify.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.msgs = append(s.msgs, m)
}
func (s *sent) DefaultChannels(context.Context) []int64 { return s.def }
func (s *sent) list() []notify.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]notify.Message(nil), s.msgs...)
}
func (s *sent) kinds() string {
	var k []string
	for _, m := range s.list() {
		k = append(k, m.Kind)
	}
	return strings.Join(k, ",")
}

type env struct {
	st   *store.Store
	m    *Manager
	sent *sent
	now  time.Time
	rule map[string]int64
	mon  store.Monitor
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, id := range []string{"nas", "web"} {
		if err := st.CreateSystem(ctx, store.System{ID: id, Name: id + "-01", Status: "online"}); err != nil {
			t.Fatal(err)
		}
	}
	ch, err := st.SaveChannel(ctx, store.Channel{Name: "ops", Type: "webhook", Enabled: true, IsDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	mon, err := st.SaveMonitor(ctx, store.Monitor{Name: "api", Type: "http", Config: []byte(`{"url":"http://x"}`), IntervalSec: 60, Retries: 1,
		TimeoutSec: 5, Enabled: true, SystemID: "nas", ContainerName: "api", Channels: []int64{ch.ID}})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{st: st, sent: &sent{def: []int64{ch.ID}}, now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), rule: map[string]int64{}, mon: mon}
	for _, r := range []store.AlertRule{
		{Name: "crash", Scope: "container", Metric: "stopped", Operator: ">", Severity: "bad", Enabled: true},
		{Name: "mem", Scope: "system", Metric: "memory", Operator: ">", Threshold: 90, Severity: "warn", Enabled: true},
	} {
		saved, err := st.SaveAlertRule(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		e.rule[r.Name] = saved.ID
	}
	e.m = New(st, e.sent, nil, slog.New(slog.DiscardHandler))
	e.m.Now = func() time.Time { return e.now }
	return e
}

func (e *env) down(t *testing.T) {
	t.Helper()
	err := e.m.Fire(context.Background(), Signal{RuleName: "Monitor down", Subject: "monitor:1", SystemID: "nas", ContainerName: "api",
		MonitorID: e.mon.ID, Severity: "bad", Source: "uptime", Text: "api is down: 502", Title: "api is down", At: e.now})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) fire(t *testing.T, rule, subject, sys, sev string) {
	t.Helper()
	err := e.m.Fire(context.Background(), Signal{RuleID: e.rule[rule], RuleName: rule, Subject: subject, SystemID: sys, Severity: sev,
		Text: rule + " on " + subject, Title: rule + " on " + subject, At: e.now})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) resolve(t *testing.T, key string) {
	t.Helper()
	if err := e.m.Resolve(context.Background(), key, Recovery{Text: "ok", At: e.now}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) incidents(t *testing.T) []store.Incident {
	t.Helper()
	list, err := e.st.Incidents(context.Background(), "", 50)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// Related alerts become one incident with one notification, and recovery
// of the outage sends one "back up".
func TestGroupsRelatedAlertsAndNotifiesOnce(t *testing.T) {
	e := newEnv(t)
	e.fire(t, "crash", "container:nas/api", "nas", "bad")
	e.now = e.now.Add(20 * time.Second)
	e.down(t)
	e.now = e.now.Add(10 * time.Second)
	e.fire(t, "mem", "system:nas", "nas", "warn")

	incs := e.incidents(t)
	if len(incs) != 1 {
		t.Fatalf("want 1 incident, got %d", len(incs))
	}
	inc := incs[0]
	if inc.RootMonitorID != e.mon.ID || inc.Title != "api is down" || inc.Severity != "bad" {
		t.Fatalf("incident not named after the outage: %+v", inc)
	}
	if got := e.sent.kinds(); got != "down" {
		t.Fatalf("want one notification, got %q", got)
	}

	// The site comes back while the crash alert still fires: one "up".
	e.now = e.now.Add(time.Minute)
	e.resolve(t, Key(0, "monitor:1"))
	if got := e.sent.kinds(); got != "down,up" {
		t.Fatalf("want down,up got %q", got)
	}
	// The rest resolving closes the incident without another message.
	e.resolve(t, Key(e.rule["crash"], "container:nas/api"))
	e.resolve(t, Key(e.rule["mem"], "system:nas"))
	if got := e.sent.kinds(); got != "down,up" {
		t.Fatalf("extra notification: %q", got)
	}
	inc = e.incidents(t)[0]
	if inc.Status != "resolved" || inc.ResolvedAt == 0 {
		t.Fatalf("incident not resolved: %+v", inc)
	}
	evs, _ := e.st.IncidentEvents(context.Background(), inc.ID)
	var texts []string
	for _, ev := range evs {
		texts = append(texts, ev.Source+":"+ev.Text)
	}
	joined := strings.Join(texts, "\n")
	for _, want := range []string{"incident opened", "Sent \"crash on container:nas/api\" to ops", "Incident resolved after"} {
		if !strings.Contains(joined, want) {
			t.Errorf("timeline lacks %q:\n%s", want, joined)
		}
	}
}

func TestUnrelatedAlertsOutsideWindowOpenNewIncident(t *testing.T) {
	e := newEnv(t)
	e.fire(t, "mem", "system:nas", "nas", "warn")
	e.now = e.now.Add(90 * time.Second)
	e.fire(t, "mem", "system:web", "web", "warn") // within 2 minutes: grouped
	e.now = e.now.Add(5 * time.Minute)
	e.fire(t, "crash", "container:other/db", "other", "bad") // unrelated and late
	if n := len(e.incidents(t)); n != 2 {
		t.Fatalf("want 2 incidents, got %d", n)
	}
}

func TestEscalationAndAcknowledge(t *testing.T) {
	e := newEnv(t)
	e.fire(t, "mem", "system:nas", "nas", "warn")
	e.now = e.now.Add(time.Minute)
	e.fire(t, "crash", "container:nas/api", "nas", "bad")
	if got := e.sent.kinds(); got != "warn,down" {
		t.Fatalf("want warn then escalation, got %q", got)
	}
	// After an acknowledgement nothing escalates.
	e2 := newEnv(t)
	e2.fire(t, "mem", "system:nas", "nas", "warn")
	inc := e2.incidents(t)[0]
	if _, err := e2.m.Acknowledge(context.Background(), inc.ID, "ann"); err != nil {
		t.Fatal(err)
	}
	e2.fire(t, "crash", "container:nas/api", "nas", "bad")
	if got := e2.sent.kinds(); got != "warn" {
		t.Fatalf("acknowledged incident escalated: %q", got)
	}
}

func TestSilencesAndQuietHours(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	if _, err := e.st.AddSilence(ctx, store.Silence{SystemID: "nas", StartsAt: e.now.Add(-time.Minute).UnixMilli(), EndsAt: e.now.Add(time.Hour).UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	e.fire(t, "crash", "container:nas/api", "nas", "bad")
	if got := e.sent.kinds(); got != "" {
		t.Fatalf("silenced alert notified: %q", got)
	}
	evs, _ := e.st.IncidentEvents(ctx, e.incidents(t)[0].ID)
	if !strings.Contains(evs[len(evs)-1].Text, "No notification: silenced") {
		t.Fatalf("timeline doesn't say why: %+v", evs)
	}

	q := newEnv(t)
	if err := SaveQuietHours(ctx, q.st, QuietHours{Enabled: true, From: "22:00", To: "07:00", TZ: "UTC"}); err != nil {
		t.Fatal(err)
	}
	q.now = time.Date(2026, 3, 1, 23, 0, 0, 0, time.UTC)
	q.fire(t, "mem", "system:nas", "nas", "warn")
	if got := q.sent.kinds(); got != "" {
		t.Fatalf("warning sent during quiet hours: %q", got)
	}
	q.fire(t, "crash", "container:nas/api", "nas", "bad")
	if got := q.sent.kinds(); got != "down" {
		t.Fatalf("critical alert held back by quiet hours: %q", got)
	}
}

func TestFlappingMutes(t *testing.T) {
	e := newEnv(t)
	e.m.FlapChanges = 4
	key := Key(e.rule["crash"], "container:nas/api")
	for range 3 {
		e.fire(t, "crash", "container:nas/api", "nas", "bad")
		e.now = e.now.Add(30 * time.Second)
		e.resolve(t, key)
		e.now = e.now.Add(30 * time.Second)
	}
	before := len(e.sent.list())
	e.fire(t, "crash", "container:nas/api", "nas", "bad")
	if len(e.sent.list()) != before {
		t.Fatalf("flapping alert notified: %q", e.sent.kinds())
	}
	a, _ := e.m.Firing(context.Background())
	if !a[key].Flapping {
		t.Fatal("alert not marked flapping")
	}
}

func TestQuietHoursOvernight(t *testing.T) {
	q := QuietHours{Enabled: true, From: "22:00", To: "07:00", TZ: "UTC"}
	for h, want := range map[int]bool{21: false, 22: true, 3: true, 7: false, 12: false} {
		if got := q.Active(time.Date(2026, 1, 1, h, 0, 0, 0, time.UTC)); got != want {
			t.Errorf("%02d:00 active=%v want %v", h, got, want)
		}
	}
}
