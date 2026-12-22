package rules

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/incidents"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Alerts receives conditions (incidents.Manager).
type Alerts interface {
	Firing(ctx context.Context) (map[string]store.Alert, error)
	Fire(ctx context.Context, s incidents.Signal) error
	Resolve(ctx context.Context, key string, r incidents.Recovery) error
}

// Engine evaluates rules on a timer.
type Engine struct {
	st     *store.Store
	alerts Alerts
	snap   func(systemID string) ingest.Snapshot
	online func(systemID string) bool
	log    *slog.Logger
	Now    func() time.Time

	pending   map[string]time.Time // key -> condition true since
	ranBefore map[string]bool      // system/container seen running
}

// New creates an engine.
func New(st *store.Store, alerts Alerts, snap func(string) ingest.Snapshot, online func(string) bool, log *slog.Logger) *Engine {
	return &Engine{st: st, alerts: alerts, snap: snap, online: online, log: log, Now: time.Now,
		pending: map[string]time.Time{}, ranBefore: map[string]bool{}}
}

// rulesVersion is "2" since 0.10 added the disk health rule.
const rulesVersion = "2"

// SeedDefaults adds the default rules once per database.
func SeedDefaults(ctx context.Context, st *store.Store) error {
	seeded, _ := st.GetKV(ctx, "rules_seeded")
	if seeded == rulesVersion {
		return nil
	}
	for _, r := range Defaults() {
		// Databases from before a default existed get just that one, once.
		if seeded != "" && r.Builtin != "disk_health" {
			continue
		}
		if _, err := st.SaveAlertRule(ctx, r); err != nil {
			return fmt.Errorf("seed rule %s: %w", r.Name, err)
		}
	}
	return st.SetKV(ctx, "rules_seeded", rulesVersion)
}

// Run evaluates every interval until ctx ends.
func (e *Engine) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := e.Tick(ctx); err != nil && ctx.Err() == nil {
			e.log.Warn("evaluate rules", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// subject strings, also used by the API and UI.
func systemSubject(id string) string                { return "system:" + id }
func containerSubject(sys, name string) string      { return "container:" + sys + "/" + name }
func monitorSubject(id int64) string                { return "monitor:" + strconv.FormatInt(id, 10) }
func ruleKey(r store.AlertRule, subj string) string { return incidents.Key(r.ID, subj) }

// Tick evaluates all rules once.
func (e *Engine) Tick(ctx context.Context) error {
	now := e.Now()
	rules, err := e.st.AlertRules(ctx)
	if err != nil {
		return err
	}
	systems, err := e.st.Systems(ctx)
	if err != nil {
		return err
	}
	// Paused servers send nothing on purpose: no rule looks at them, and
	// what fired for them resolves.
	systems = slices.DeleteFunc(systems, func(x store.System) bool { return x.Paused })
	monitors, err := e.st.Monitors(ctx)
	if err != nil {
		return err
	}
	firing, err := e.alerts.Firing(ctx)
	if err != nil {
		return err
	}
	snaps := map[string]ingest.Snapshot{}
	for _, s := range systems {
		snaps[s.ID] = e.snap(s.ID)
		for _, c := range snaps[s.ID].Containers {
			if c.State == "running" || c.State == "restarting" {
				e.ranBefore[s.ID+"/"+c.Name] = true
			}
		}
	}
	keep := map[string]bool{} // firing keys still accounted for

	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		switch r.Scope {
		case "system":
			for _, s := range systems {
				if r.SystemID != "" && r.SystemID != s.ID {
					continue
				}
				subj := systemSubject(s.ID)
				rd := systemReading(r, s, snaps[s.ID], e.online(s.ID), now)
				e.apply(ctx, r, subj, rd, now, firing, keep, incidents.Signal{SystemID: s.ID, Source: sourceFor(r)}, s.Name)
			}
		case "container":
			for _, s := range systems {
				if r.SystemID != "" && r.SystemID != s.ID {
					continue
				}
				sn := snaps[s.ID]
				if !e.online(s.ID) {
					// No fresh data: keep what fired, start nothing.
					for k, a := range firing {
						if a.RuleID == r.ID && a.SystemID == s.ID {
							keep[k] = true
						}
					}
					continue
				}
				var hostMem uint64
				if sn.Host != nil {
					hostMem = sn.Host.MemTotal
				}
				for _, c := range sn.Containers {
					if r.ContainerName != "" && r.ContainerName != c.Name {
						continue
					}
					key := s.ID + "/" + c.Name
					subj := containerSubject(s.ID, c.Name)
					rd := containerReading(r, c, hostMem, e.ranBefore[key] || firing[ruleKey(r, subj)].ID != 0)
					e.apply(ctx, r, subj, rd, now, firing, keep, incidents.Signal{SystemID: s.ID, ContainerName: c.Name, Source: sourceFor(r)}, s.Name)
				}
			}
		case "monitor":
			for _, m := range monitors {
				if r.MonitorID != 0 && r.MonitorID != m.ID {
					continue
				}
				rd := monitorReading(r, m, now)
				e.apply(ctx, r, monitorSubject(m.ID), rd, now, firing, keep,
					incidents.Signal{SystemID: m.SystemID, ContainerName: m.ContainerName, MonitorID: m.ID, Source: "uptime"}, "")
			}
		}
	}
	// Rule alerts nothing vouched for: rule deleted or disabled, or the
	// subject is gone.
	for k, a := range firing {
		if keep[k] || (a.RuleID == 0 && a.MonitorID > 0) {
			continue
		}
		if err := e.alerts.Resolve(ctx, k, incidents.Recovery{Text: "No longer applies: " + a.Text, At: now}); err != nil {
			return err
		}
	}
	for k := range e.pending {
		if !keep[k] {
			delete(e.pending, k)
		}
	}
	return e.reconcileMonitors(ctx, monitors, firing, now)
}

func sourceFor(r store.AlertRule) string {
	switch {
	case r.Scope == "container" && (r.Metric == "stopped" || r.Metric == "restarting" || r.Metric == "unhealthy"):
		return "container"
	case r.Scope == "monitor":
		return "uptime"
	}
	return "metrics"
}

// apply moves one rule/subject through pending → firing → resolved.
func (e *Engine) apply(ctx context.Context, r store.AlertRule, subj string, rd reading, now time.Time,
	firing map[string]store.Alert, keep map[string]bool, base incidents.Signal, host string) {
	key := ruleKey(r, subj)
	_, isFiring := firing[key]
	if !rd.known {
		if isFiring {
			keep[key] = true
		}
		if _, ok := e.pending[key]; ok {
			keep[key] = true
		}
		return
	}
	if !rd.cond {
		delete(e.pending, key)
		if isFiring {
			keep[key] = true // handled here
			if err := e.alerts.Resolve(ctx, key, incidents.Recovery{Text: rd.back, Title: "Resolved: " + rd.what, Body: rd.back, At: now}); err != nil {
				e.log.Warn("resolve alert", "rule", r.Name, "err", err)
			}
		}
		return
	}
	keep[key] = true
	if isFiring {
		return
	}
	since, ok := e.pending[key]
	if !ok {
		since = now
		e.pending[key] = now
	}
	if now.Sub(since) < time.Duration(r.ForSec)*time.Second {
		return
	}
	delete(e.pending, key)
	s := base
	s.RuleID, s.RuleName, s.Subject, s.Severity, s.Value, s.At = r.ID, r.Name, subj, r.Severity, rd.value, now
	s.Text = rd.what
	s.Title = rd.what
	if host != "" && !strings.Contains(rd.what, host) {
		s.Title = rd.what + " on " + host
	}
	s.Body = describe(r)
	if err := e.alerts.Fire(ctx, s); err != nil {
		e.log.Warn("fire alert", "rule", r.Name, "err", err)
	}
}

// describe explains the rule in a notification.
func describe(r store.AlertRule) string {
	m, _ := FindMetric(r.Scope, r.Metric)
	text := "Rule: " + r.Name
	if !m.Binary {
		text += fmt.Sprintf(" (%s %s %g%s", m.Label, r.Operator, r.Threshold, m.Unit)
		if r.ForSec > 0 {
			text += " for " + (time.Duration(r.ForSec) * time.Second).String()
		}
		text += ")"
	} else if r.ForSec > 0 {
		text += " (for " + (time.Duration(r.ForSec) * time.Second).String() + ")"
	}
	return text
}

// reconcileMonitors keeps monitor-down alerts in step with monitor state:
// it resolves alerts of monitors that were paused, deleted or recovered
// without a notification (e.g. during maintenance), and on the first tick
// adopts monitors that were already down before this version, quietly.
func (e *Engine) reconcileMonitors(ctx context.Context, monitors []store.Monitor, firing map[string]store.Alert, now time.Time) error {
	byID := map[int64]store.Monitor{}
	for _, m := range monitors {
		byID[m.ID] = m
	}
	for k, a := range firing {
		if a.RuleID != 0 || a.MonitorID == 0 {
			continue
		}
		m, ok := byID[a.MonitorID]
		switch {
		case !ok:
			_ = e.alerts.Resolve(ctx, k, incidents.Recovery{Text: "Monitor deleted", At: now})
		case !m.Enabled:
			_ = e.alerts.Resolve(ctx, k, incidents.Recovery{Text: m.Name + " paused", At: now})
		case m.Notified != store.MonitorDown:
			_ = e.alerts.Resolve(ctx, k, incidents.Recovery{Text: m.Name + " is up", At: now})
		}
	}
	for _, m := range monitors {
		subj := monitorSubject(m.ID)
		// A monitor that just went down is reported by the engine itself;
		// only adopt ones that have been down a while (from before an
		// upgrade, or seeded) so the two never race.
		if !m.Enabled || m.Notified != store.MonitorDown || now.Sub(time.UnixMilli(m.LastChangeAt)) < time.Minute {
			continue
		}
		if _, ok := firing[incidents.Key(0, subj)]; ok {
			continue
		}
		s := MonitorDownSignal(m, m.LastMsg)
		s.Quiet = true
		if err := e.alerts.Fire(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

// MonitorDownSignal is the alert for a monitor that went down.
func MonitorDownSignal(m store.Monitor, msg string) incidents.Signal {
	return incidents.Signal{RuleName: "Monitor down", Subject: monitorSubject(m.ID), SystemID: m.SystemID, ContainerName: m.ContainerName,
		MonitorID: m.ID, Severity: "bad", Source: "uptime", Text: m.Name + " is down: " + msg, Title: m.Name + " is down", Body: msg}
}

// MonitorKey is the alert key of a monitor's down alert.
func MonitorKey(id int64) string { return incidents.Key(0, monitorSubject(id)) }

// HookMonitors routes monitor down/up changes to the incident manager.
func HookMonitors(eng *monitor.Engine, mgr *incidents.Manager, log *slog.Logger) {
	eng.OnChange = func(ctx context.Context, m store.Monitor, kind string, msg notify.Message, r monitor.Result) {
		var err error
		if kind == "down" {
			s := MonitorDownSignal(m, r.Msg)
			s.Title, s.Body, s.At = msg.Title, msg.Body, msg.Time
			err = mgr.Fire(ctx, s)
		} else {
			err = mgr.Resolve(ctx, MonitorKey(m.ID), incidents.Recovery{Text: msg.Title, Title: msg.Title, Body: msg.Body, At: msg.Time})
		}
		if err != nil && ctx.Err() == nil {
			log.Warn("monitor alert", "monitor", m.Name, "err", err)
		}
	}
}
