package monitor

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

type received struct {
	mu   sync.Mutex
	msgs []notify.Message
	at   []time.Time
}

func (r *received) add(m notify.Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, m)
	r.at = append(r.at, time.Now())
}

func (r *received) snapshot() ([]notify.Message, []time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]notify.Message(nil), r.msgs...), append([]time.Time(nil), r.at...)
}

func newEnv(t *testing.T) (*store.Store, *notify.Notifier) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secretbox.New([]byte("test-secret-test-secret-test-secret"))
	n := notify.New(st, box, slog.New(slog.DiscardHandler))
	n.Backoff = []time.Duration{50 * time.Millisecond}
	return st, n
}

// The phase's "done when": a downed site is detected within interval ×
// retries, one notification is sent (not one per check), and recovery sends
// one "back up".
func TestDownDetectedOnceAndRecoveryOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, n := newEnv(t)

	var healthy atomic.Bool
	healthy.Store(true)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !healthy.Load() {
			http.Error(w, "boom", http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, "all good")
	}))
	defer site.Close()

	var got received
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var m notify.Message
		_ = json.NewDecoder(r.Body).Decode(&m)
		got.add(m)
	}))
	defer hook.Close()

	enc, _ := n.Seal(notify.Config{URL: hook.URL})
	ch, err := st.SaveChannel(ctx, store.Channel{Name: "hook", Type: "webhook", ConfigEnc: enc, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	const interval, retries = 1, 3
	cfg, _ := json.Marshal(Config{URL: site.URL, Keyword: "good"})
	m, err := st.SaveMonitor(ctx, store.Monitor{Name: "site", Type: "http", Config: cfg, IntervalSec: interval, RetryIntervalSec: interval,
		Retries: retries, TimeoutSec: 2, Enabled: true, Channels: []int64{ch.ID}})
	if err != nil {
		t.Fatal(err)
	}

	var events []store.Event
	var evMu sync.Mutex
	eng := New(st, &Checker{}, n, nil, func(_ context.Context, e store.Event) {
		evMu.Lock()
		events = append(events, e)
		evMu.Unlock()
	}, slog.New(slog.DiscardHandler))
	go func() { _ = eng.Run(ctx) }()

	waitFor(t, 5*time.Second, "monitor up", func() bool {
		cur, _ := st.Monitor(ctx, m.ID)
		return cur.Status == store.MonitorUp
	})

	healthy.Store(false)
	downAt := time.Now()
	waitFor(t, 10*time.Second, "down notification", func() bool { msgs, _ := got.snapshot(); return len(msgs) >= 1 })
	msgs, at := got.snapshot()
	took := at[0].Sub(downAt)
	limit := time.Duration(interval*retries)*time.Second + 1500*time.Millisecond // jitter + request time
	t.Logf("down detected and notified after %s (limit interval × retries = %ds)", took.Round(10*time.Millisecond), interval*retries)
	if took > limit {
		t.Fatalf("took %s, want within %s", took, limit)
	}
	if msgs[0].Kind != "down" || msgs[0].Title != "site is down" {
		t.Fatalf("first message = %+v", msgs[0])
	}

	// Several more failing checks: still exactly one notification.
	time.Sleep(4 * time.Second)
	if msgs, _ := got.snapshot(); len(msgs) != 1 {
		t.Fatalf("got %d notifications while down, want 1", len(msgs))
	}

	healthy.Store(true)
	waitFor(t, 5*time.Second, "back up notification", func() bool { msgs, _ := got.snapshot(); return len(msgs) >= 2 })
	time.Sleep(3 * time.Second)
	msgs, _ = got.snapshot()
	if len(msgs) != 2 || msgs[1].Kind != "up" || msgs[1].Title != "site is back up" {
		t.Fatalf("messages = %+v", msgs)
	}
	t.Logf("recovery message: %q", msgs[1].Body)

	evMu.Lock()
	if len(events) != 2 || events[0].Kind != "monitor.down" || events[1].Kind != "monitor.up" {
		t.Fatalf("events = %+v", events)
	}
	evMu.Unlock()
	log, _ := st.Notifications(ctx, m.ID, 10)
	if len(log) != 2 || !log[0].OK || !log[1].OK {
		t.Fatalf("notification log = %+v", log)
	}
	stats, _ := st.MonitorStats(ctx, time.Now())
	if s := stats[m.ID]; s.Uptime24h == nil || *s.Uptime24h <= 0 || *s.Uptime24h >= 100 {
		t.Fatalf("uptime = %+v", s)
	}
}

func TestMaintenanceSuppressesNotifications(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, n := newEnv(t)
	var got received
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var m notify.Message
		_ = json.NewDecoder(r.Body).Decode(&m)
		got.add(m)
	}))
	defer hook.Close()
	enc, _ := n.Seal(notify.Config{URL: hook.URL})
	ch, _ := st.SaveChannel(ctx, store.Channel{Name: "hook", Type: "webhook", ConfigEnc: enc, Enabled: true})

	// A closed port: always down.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cfg, _ := json.Marshal(Config{Host: "127.0.0.1", Port: port})
	m, _ := st.SaveMonitor(ctx, store.Monitor{Name: "db", Type: "tcp", Config: cfg, IntervalSec: 1, RetryIntervalSec: 1, Retries: 1, TimeoutSec: 1,
		Enabled: true, Channels: []int64{ch.ID}})
	now := time.Now()
	if _, err := st.SaveMaintenance(ctx, store.Maintenance{Name: "upgrade", StartsAt: now.Add(-time.Minute).UnixMilli(),
		EndsAt: now.Add(time.Hour).UnixMilli(), Recurrence: "none", Monitors: []int64{m.ID}}); err != nil {
		t.Fatal(err)
	}
	eng := New(st, &Checker{}, n, nil, nil, slog.New(slog.DiscardHandler))
	go func() { _ = eng.Run(ctx) }()
	waitFor(t, 5*time.Second, "maintenance status", func() bool {
		cur, _ := st.Monitor(ctx, m.ID)
		return cur.Status == store.MonitorMaintenance && cur.FailCount >= 2
	})
	n.Wait()
	if msgs, _ := got.snapshot(); len(msgs) != 0 {
		t.Fatalf("notified during maintenance: %+v", msgs)
	}
	bars, _ := st.DailyBars(ctx, []int64{m.ID}, 1, time.Now())
	if b := bars[m.ID][0]; b.Down != 0 || b.Maint == 0 {
		t.Fatalf("maintenance counted as downtime: %+v", b)
	}
}

func TestPushMonitor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, n := newEnv(t)
	m, _ := st.SaveMonitor(ctx, store.Monitor{Name: "backup job", Type: "push", Config: json.RawMessage(`{}`), IntervalSec: 1, Retries: 2,
		TimeoutSec: 1, Enabled: true, PushToken: "tok123"})
	eng := New(st, &Checker{}, n, nil, nil, slog.New(slog.DiscardHandler))
	go func() { _ = eng.Run(ctx) }()
	waitFor(t, 2*time.Second, "runner", func() bool { return eng.Push(ctx, "tok123", Result{OK: true, Msg: "ok"}) == nil })
	waitFor(t, 2*time.Second, "up after push", func() bool {
		cur, _ := st.Monitor(ctx, m.ID)
		return cur.Status == store.MonitorUp
	})
	if err := eng.Push(ctx, "nope", Result{OK: true}); err != ErrUnknownPush {
		t.Fatalf("unknown token: %v", err)
	}
	// No pushes: down after 2 missed intervals.
	waitFor(t, 5*time.Second, "down after missed pushes", func() bool {
		cur, _ := st.Monitor(ctx, m.ID)
		return cur.Status == store.MonitorDown
	})
}

func waitFor(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
