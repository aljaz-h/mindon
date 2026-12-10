package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Dispatcher sends notifications (implemented by notify.Notifier).
type Dispatcher interface {
	Dispatch(ctx context.Context, channelIDs []int64, monitorID int64, m notify.Message)
}

// Publisher broadcasts live updates (implemented by live.Broker).
type Publisher interface {
	Publish(topic, typ string, payload any)
}

// Engine schedules every enabled monitor and turns results into state,
// events and notifications.
type Engine struct {
	st      *store.Store
	checker *Checker
	notify  Dispatcher
	pub     Publisher
	events  func(context.Context, store.Event)
	log     *slog.Logger
	// BaseURL returns the hub's public URL for links in notifications.
	BaseURL func() string
	// OnChange, when set, receives each down/up change instead of the
	// engine notifying the monitor's channels itself (the incident manager
	// groups and sends them).
	OnChange func(ctx context.Context, m store.Monitor, kind string, msg notify.Message, r Result)

	mu      sync.Mutex
	ctx     context.Context
	runners map[int64]*runner
}

type runner struct {
	cancel context.CancelFunc
	done   chan struct{}
	pushes chan Result
}

// New creates an engine. events stores and broadcasts feed events.
func New(st *store.Store, checker *Checker, d Dispatcher, pub Publisher, events func(context.Context, store.Event), log *slog.Logger) *Engine {
	return &Engine{st: st, checker: checker, notify: d, pub: pub, events: events, log: log, runners: map[int64]*runner{},
		BaseURL: func() string { return "" }}
}

// Run starts all enabled monitors and blocks until ctx ends.
func (e *Engine) Run(ctx context.Context) error {
	e.mu.Lock()
	e.ctx = ctx
	e.mu.Unlock()
	list, err := e.st.Monitors(ctx)
	if err != nil {
		return fmt.Errorf("load monitors: %w", err)
	}
	for _, m := range list {
		if m.Enabled {
			e.start(m)
		}
	}
	<-ctx.Done()
	e.mu.Lock()
	rs := e.runners
	e.runners = map[int64]*runner{}
	e.mu.Unlock()
	for _, r := range rs {
		r.cancel()
		<-r.done
	}
	return nil
}

// Reload restarts a monitor after its settings changed (or stops it when
// it was deleted or paused).
func (e *Engine) Reload(ctx context.Context, id int64) {
	e.stop(id)
	m, err := e.st.Monitor(ctx, id)
	if err != nil {
		e.publish(id, nil)
		return
	}
	e.publish(id, &m)
	if m.Enabled {
		e.start(m)
	}
}

func (e *Engine) stop(id int64) {
	e.mu.Lock()
	r := e.runners[id]
	delete(e.runners, id)
	e.mu.Unlock()
	if r != nil {
		r.cancel()
		<-r.done
	}
}

func (e *Engine) start(m store.Monitor) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx == nil || e.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(e.ctx)
	r := &runner{cancel: cancel, done: make(chan struct{}), pushes: make(chan Result, 8)}
	e.runners[m.ID] = r
	go func() {
		defer close(r.done)
		if m.Type == "push" {
			e.runPush(ctx, m, r.pushes)
		} else {
			e.runChecks(ctx, m)
		}
	}()
}

// ErrUnknownPush means no enabled push monitor has the token.
var ErrUnknownPush = errors.New("unknown or paused push monitor")

// Push records a heartbeat for a push monitor.
func (e *Engine) Push(ctx context.Context, token string, r Result) error {
	m, err := e.st.MonitorByPushToken(ctx, token)
	if err != nil || !m.Enabled {
		return ErrUnknownPush
	}
	e.mu.Lock()
	run := e.runners[m.ID]
	e.mu.Unlock()
	if run == nil {
		return ErrUnknownPush
	}
	select {
	case run.pushes <- r:
	default: // a flood of pushes: the queued ones already tell the story
	}
	return nil
}

func (e *Engine) runChecks(ctx context.Context, m store.Monitor) {
	cfg, err := ParseConfig(m.Type, m.Config)
	spec := Spec{Type: m.Type, Config: cfg, Timeout: time.Duration(max(1, m.TimeoutSec)) * time.Second, SystemID: m.SystemID, ContainerName: m.ContainerName}
	// Spread monitors out so they don't all fire at once after a restart.
	first := time.Duration(rand.Int64N(int64(min(time.Duration(m.IntervalSec)*time.Second, 10*time.Second)) + 1))
	timer := time.NewTimer(first)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		var r Result
		if err != nil {
			r = fail("invalid settings: %v", err)
		} else {
			r = e.checker.Check(ctx, spec)
		}
		if ctx.Err() != nil {
			return
		}
		e.process(ctx, &m, cfg, r)
		timer.Reset(e.nextDelay(m))
	}
}

// nextDelay uses the retry interval while confirming a failure, and adds
// ±5% jitter.
func (e *Engine) nextDelay(m store.Monitor) time.Duration {
	sec := m.IntervalSec
	if m.FailCount > 0 && m.Status != store.MonitorDown && m.RetryIntervalSec > 0 {
		sec = min(sec, m.RetryIntervalSec)
	}
	d := time.Duration(max(1, sec)) * time.Second
	j := time.Duration(rand.Int64N(int64(d)/10+1)) - d/20
	return d + j
}

// runPush waits for heartbeats; each interval without one counts as a
// failed check.
func (e *Engine) runPush(ctx context.Context, m store.Monitor, pushes <-chan Result) {
	interval := time.Duration(max(1, m.IntervalSec)) * time.Second
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-pushes:
			e.process(ctx, &m, Config{}, r)
		case <-timer.C:
			e.process(ctx, &m, Config{}, fail("no push received in %s", shortDur(interval)))
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(interval)
	}
}

// process applies one result: state, history, events and notifications.
func (e *Engine) process(ctx context.Context, m *store.Monitor, cfg Config, r Result) {
	now := time.Now()
	maint := e.inMaintenance(ctx, m.ID, now)
	prev := m.Status
	if r.OK {
		m.FailCount = 0
	} else {
		m.FailCount++
	}
	status := store.MonitorPending
	switch {
	case r.OK:
		status = store.MonitorUp
	case m.FailCount >= max(1, m.Retries) || prev == store.MonitorDown:
		status = store.MonitorDown
	}
	if maint {
		status = store.MonitorMaintenance
	}
	downSince := m.LastChangeAt
	if status != prev {
		m.LastChangeAt = now.UnixMilli()
	}
	// One notification per change: down once, up once after a down.
	kind := ""
	if !maint {
		switch {
		case status == store.MonitorDown && m.Notified != store.MonitorDown:
			kind, m.Notified = "down", store.MonitorDown
		case status == store.MonitorUp && m.Notified == store.MonitorDown:
			kind, m.Notified = "up", ""
		}
	}
	m.Status = status
	m.LastCheckAt = now.UnixMilli()
	m.LastLatencyMS = r.LatencyMS
	m.LastMsg = r.Msg
	if r.CertExpires > 0 {
		m.CertExpiresAt = r.CertExpires
	}
	rec := store.CheckRecord{TS: now.UnixMilli(), OK: r.OK, LatencyMS: r.LatencyMS, Msg: r.Msg, Maint: maint}
	st := store.MonitorState{Status: m.Status, FailCount: m.FailCount, Notified: m.Notified, LastCheckAt: m.LastCheckAt,
		LastChangeAt: m.LastChangeAt, LastLatencyMS: m.LastLatencyMS, LastMsg: m.LastMsg, CertExpiresAt: r.CertExpires}
	if err := e.st.RecordCheck(ctx, m.ID, rec, st); err != nil {
		if ctx.Err() == nil {
			e.log.Warn("record check", "monitor", m.Name, "err", err)
		}
		return
	}
	e.publish(m.ID, m)
	if kind == "" {
		return
	}
	target := cfg.Target(m.Type)
	msg := notify.Message{Kind: kind, Monitor: m.Name, Target: target, Status: status, Time: now, Link: e.link(m.ID)}
	ev := store.Event{TS: now.UnixMilli(), SystemID: m.SystemID, Source: "monitor", Kind: "monitor." + kind,
		Ref: fmt.Sprintf(`{"monitorId":%d}`, m.ID)}
	if kind == "down" {
		msg.Title = m.Name + " is down"
		msg.Body = r.Msg
		if m.Retries > 1 {
			msg.Body += fmt.Sprintf(" (failed %d checks in a row)", m.FailCount)
		}
		if target != "" {
			msg.Body += "\n" + target
		}
		ev.Severity, ev.Text = "bad", fmt.Sprintf("%s is down: %s", m.Name, r.Msg)
	} else {
		dur := ""
		if downSince > 0 {
			dur = " after " + shortDur(now.Sub(time.UnixMilli(downSince)))
		}
		msg.Title = m.Name + " is back up"
		msg.Body = "Back up" + dur
		if r.LatencyMS != nil {
			msg.Body += fmt.Sprintf(" · %.0f ms", *r.LatencyMS)
		}
		if target != "" {
			msg.Body += "\n" + target
		}
		ev.Severity, ev.Text = "ok", m.Name+" is back up"+dur
	}
	if e.events != nil {
		e.events(ctx, ev)
	}
	if e.OnChange != nil {
		e.OnChange(ctx, *m, kind, msg, r)
		return
	}
	if e.notify != nil && len(m.Channels) > 0 {
		e.notify.Dispatch(context.WithoutCancel(ctx), m.Channels, m.ID, msg)
	}
}

func (e *Engine) inMaintenance(ctx context.Context, id int64, at time.Time) bool {
	list, err := e.st.Maintenances(ctx)
	if err != nil {
		return false
	}
	for _, w := range list {
		if w.Covers(id) && w.ActiveAt(at) {
			return true
		}
	}
	return false
}

func (e *Engine) link(id int64) string {
	base := e.BaseURL()
	if base == "" {
		return ""
	}
	return base + "/monitors/" + strconv.FormatInt(id, 10)
}

// MonitorUpdate is the live payload for a changed monitor (nil = deleted).
type MonitorUpdate struct {
	ID      int64          `json:"id"`
	Monitor *store.Monitor `json:"monitor"`
}

func (e *Engine) publish(id int64, m *store.Monitor) {
	if e.pub == nil {
		return
	}
	if m != nil {
		cp := *m
		cp.PushToken = "" // push URLs are secrets; the detail endpoint has them
		cp.Config = json.RawMessage("null")
		m = &cp
	}
	e.pub.Publish("", "monitor.update", MonitorUpdate{ID: id, Monitor: m})
}

func shortDur(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}
