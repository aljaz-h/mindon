// Package incidents turns alerts into incidents: it groups related alerts,
// decides who gets told (silences, acknowledgements, quiet hours, flapping),
// and builds each incident's timeline and likely cause (see correlate.go).
package incidents

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Signal is an alert condition that started (from a rule or a monitor).
type Signal struct {
	RuleID        int64 // 0 for monitor down
	RuleName      string
	Subject       string // system:<id>, container:<system>/<name>, monitor:<id>
	SystemID      string
	ContainerName string
	MonitorID     int64
	Severity      string // warn, bad
	Value         *float64
	Source        string // timeline chip: metrics, container, uptime, alert
	Text          string // timeline and alert list text
	Title, Body   string // notification
	At            time.Time
	// Quiet records the alert without notifying (e.g. state carried over
	// from before an upgrade).
	Quiet bool
}

// Key identifies the condition: one firing alert per rule and subject.
func (s Signal) Key() string { return Key(s.RuleID, s.Subject) }

// Key builds an alert key.
func Key(ruleID int64, subject string) string { return strconv.FormatInt(ruleID, 10) + "|" + subject }

func alertKey(a store.Alert) string { return Key(a.RuleID, a.Subject) }

// Recovery describes how a condition ended.
type Recovery struct {
	Text        string
	Title, Body string
	At          time.Time
}

// Dispatcher sends notifications (notify.Notifier).
type Dispatcher interface {
	Dispatch(ctx context.Context, channelIDs []int64, monitorID int64, m notify.Message)
	DefaultChannels(ctx context.Context) []int64
}

// Publisher broadcasts live updates (live.Broker).
type Publisher interface {
	Publish(topic, typ string, payload any)
}

// Manager owns alerts and incidents.
type Manager struct {
	st     *store.Store
	notify Dispatcher
	pub    Publisher
	log    *slog.Logger
	// Correlator builds timelines; nil disables correlation (tests).
	Correlator *Correlator
	// BaseURL returns the hub's public URL for links.
	BaseURL func() string
	// GroupWindow: an alert within this long of an incident's last alert
	// joins it even when it isn't obviously related.
	GroupWindow time.Duration
	// Flapping: FlapChanges state changes within FlapWindow mute a subject.
	FlapWindow  time.Duration
	FlapChanges int
	Now         func() time.Time

	mu    sync.Mutex
	flaps map[string][]int64
	corr  sync.Map // incident id -> *sync.Mutex
}

// New creates a manager.
func New(st *store.Store, d Dispatcher, pub Publisher, log *slog.Logger) *Manager {
	return &Manager{st: st, notify: d, pub: pub, log: log, BaseURL: func() string { return "" },
		GroupWindow: 2 * time.Minute, FlapWindow: 30 * time.Minute, FlapChanges: 6, Now: time.Now, flaps: map[string][]int64{}}
}

func rank(sev string) int {
	switch sev {
	case "bad":
		return 2
	case "warn":
		return 1
	}
	return 0
}

// Firing reports the keys of every firing alert.
func (m *Manager) Firing(ctx context.Context) (map[string]store.Alert, error) {
	list, err := m.st.FiringAlerts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.Alert, len(list))
	for _, a := range list {
		out[alertKey(a)] = a
	}
	return out, nil
}

// Fire records that a condition started. A condition already firing is
// updated in place (value, text, severity).
func (m *Manager) Fire(ctx context.Context, s Signal) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := s.At
	if now.IsZero() {
		now = m.Now()
	}
	firing, err := m.Firing(ctx)
	if err != nil {
		return err
	}
	if a, ok := firing[s.Key()]; ok {
		a.Value, a.Text = s.Value, s.Text
		_, err := m.st.SaveAlert(ctx, a)
		return err
	}
	a := store.Alert{RuleID: s.RuleID, RuleName: s.RuleName, Subject: s.Subject, SystemID: s.SystemID, ContainerName: s.ContainerName,
		MonitorID: s.MonitorID, Severity: s.Severity, State: "firing", StartedAt: now.UnixMilli(), Value: s.Value, Text: s.Text}
	a.Flapping = m.flap(s.Key(), now)
	a.Silenced = m.silenced(ctx, a, now)

	inc, isNew, err := m.incidentFor(ctx, a, now)
	if err != nil {
		return err
	}
	if isNew {
		inc = store.Incident{Title: s.Title, Status: "open", Severity: s.Severity, StartedAt: now.UnixMilli(), SystemID: s.SystemID,
			ContainerName: s.ContainerName, RootMonitorID: s.MonitorID}
	} else {
		if s.MonitorID > 0 && inc.RootMonitorID == 0 {
			// An outage users can see names the incident.
			inc.RootMonitorID, inc.Title = s.MonitorID, s.Title
		}
		if inc.SystemID == "" {
			inc.SystemID = s.SystemID
		}
		if inc.ContainerName == "" && (inc.SystemID == s.SystemID || inc.SystemID == "") {
			inc.ContainerName = s.ContainerName
		}
		if rank(s.Severity) > rank(inc.Severity) {
			inc.Severity = s.Severity
		}
	}
	inc.LastAlertAt, inc.UpdatedAt = now.UnixMilli(), now.UnixMilli()
	if inc, err = m.st.SaveIncident(ctx, inc); err != nil {
		return err
	}
	a.IncidentID = inc.ID
	if a, err = m.st.SaveAlert(ctx, a); err != nil {
		return err
	}
	src := s.Source
	if src == "" {
		src = "alert"
	}
	text := s.Text
	if isNew {
		text += " → incident opened"
	}
	m.timeline(ctx, inc.ID, store.IncidentEvent{TS: now.UnixMilli(), Source: src, Kind: "alert.fire", Text: text,
		Ref: fmt.Sprintf(`{"alertId":%d}`, a.ID)})

	switch {
	case s.Quiet:
		inc.NotifiedSeverity = s.Severity
	case isNew:
		m.maybeNotify(ctx, &inc, a, s, "open", now)
	case rank(s.Severity) > rank(inc.NotifiedSeverity) && inc.Status != "acknowledged":
		m.maybeNotify(ctx, &inc, a, s, "escalate", now)
	}
	if _, err := m.st.SaveIncident(ctx, inc); err != nil {
		return err
	}
	m.changed(inc)
	m.correlateAsync(inc.ID)
	return nil
}

// Resolve records that a condition ended. Unknown keys are ignored.
func (m *Manager) Resolve(ctx context.Context, key string, r Recovery) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := r.At
	if now.IsZero() {
		now = m.Now()
	}
	firing, err := m.Firing(ctx)
	if err != nil {
		return err
	}
	a, ok := firing[key]
	if !ok {
		return nil
	}
	m.flap(key, now)
	a.State, a.ResolvedAt = "resolved", now.UnixMilli()
	if _, err := m.st.SaveAlert(ctx, a); err != nil {
		return err
	}
	if a.IncidentID == 0 {
		return nil
	}
	inc, err := m.st.Incident(ctx, a.IncidentID)
	if err != nil {
		return err
	}
	text := r.Text
	if text == "" {
		text = "Resolved: " + a.Text
	}
	src := "alert"
	if a.RuleID == 0 && a.MonitorID > 0 {
		src = "uptime"
	}
	m.timeline(ctx, inc.ID, store.IncidentEvent{TS: now.UnixMilli(), Source: src, Kind: "alert.resolve", Text: text,
		Ref: fmt.Sprintf(`{"alertId":%d}`, a.ID)})

	stillFiring := 0
	for _, f := range firing {
		if f.IncidentID == inc.ID && f.ID != a.ID {
			stillFiring++
		}
	}
	rootRecovered := a.MonitorID > 0 && a.MonitorID == inc.RootMonitorID && a.RuleID == 0
	inc.UpdatedAt = now.UnixMilli()
	if stillFiring == 0 && inc.Status != "resolved" {
		inc.Status, inc.ResolvedAt = "resolved", now.UnixMilli()
		m.timeline(ctx, inc.ID, store.IncidentEvent{TS: now.UnixMilli() + 1, Source: "alert", Kind: "incident.resolve",
			Text: "Incident resolved after " + shortDur(now.Sub(time.UnixMilli(inc.StartedAt)))})
	}
	// Tell people the good news once: when the outage they were told about
	// is over, or the whole incident is.
	if inc.NotifiedSeverity != "" && inc.SilencedUntil <= now.UnixMilli() && (stillFiring == 0 || rootRecovered) {
		title := r.Title
		if title == "" || (inc.RootMonitorID != 0 && !rootRecovered) {
			title = "Resolved: " + inc.Title
		}
		body := r.Body
		if stillFiring == 0 {
			body = strings.TrimSpace(body + "\nIncident #" + strconv.FormatInt(inc.ID, 10) + " resolved after " + shortDur(now.Sub(time.UnixMilli(inc.StartedAt))) + ".")
		} else {
			body = strings.TrimSpace(fmt.Sprintf("%s\n%d related alert(s) still firing in incident #%d.", body, stillFiring, inc.ID))
		}
		m.send(ctx, &inc, a.MonitorID, notify.Message{Kind: "up", Title: title, Body: body, Status: "up"}, now)
		inc.NotifiedSeverity = ""
	}
	if _, err := m.st.SaveIncident(ctx, inc); err != nil {
		return err
	}
	m.changed(inc)
	m.correlateAsync(inc.ID)
	return nil
}

// incidentFor finds the open incident an alert belongs to.
func (m *Manager) incidentFor(ctx context.Context, a store.Alert, now time.Time) (store.Incident, bool, error) {
	open, err := m.st.OpenIncidents(ctx)
	if err != nil {
		return store.Incident{}, false, err
	}
	var recent *store.Incident
	for i := range open {
		inc := open[i]
		if related(inc, a) {
			return inc, false, nil
		}
		alerts, err := m.st.IncidentAlerts(ctx, inc.ID)
		if err != nil {
			return store.Incident{}, false, err
		}
		for _, x := range alerts {
			if x.Subject == a.Subject || (a.SystemID != "" && x.SystemID == a.SystemID) {
				return inc, false, nil
			}
		}
		if now.UnixMilli()-inc.LastAlertAt <= m.GroupWindow.Milliseconds() && recent == nil {
			recent = &open[i]
		}
	}
	if recent != nil {
		return *recent, false, nil
	}
	return store.Incident{}, true, nil
}

// related: same host, or the same monitor.
func related(inc store.Incident, a store.Alert) bool {
	return (a.SystemID != "" && inc.SystemID == a.SystemID) || (a.MonitorID > 0 && inc.RootMonitorID == a.MonitorID)
}

// flap records a state change and reports whether the subject is flapping.
func (m *Manager) flap(key string, now time.Time) bool {
	cut := now.Add(-m.FlapWindow).UnixMilli()
	list := m.flaps[key][:0:0]
	for _, t := range m.flaps[key] {
		if t >= cut {
			list = append(list, t)
		}
	}
	list = append(list, now.UnixMilli())
	m.flaps[key] = list
	return len(list) >= m.FlapChanges
}

func (m *Manager) silenced(ctx context.Context, a store.Alert, now time.Time) bool {
	list, err := m.st.Silences(ctx, now.UnixMilli())
	if err != nil {
		return false
	}
	for _, x := range list {
		if x.Matches(a, now.UnixMilli()) {
			return true
		}
	}
	return false
}

// maybeNotify sends an "opened" or "escalated" message unless something
// mutes it, and says on the timeline why not.
func (m *Manager) maybeNotify(ctx context.Context, inc *store.Incident, a store.Alert, s Signal, why string, now time.Time) {
	reason := ""
	switch {
	case a.Silenced:
		reason = "silenced"
	case a.Flapping:
		reason = "flapping (" + strconv.Itoa(m.FlapChanges) + " changes in " + shortDur(m.FlapWindow) + ")"
	case inc.SilencedUntil > now.UnixMilli():
		reason = "incident silenced"
	case s.Severity != "bad" && LoadQuietHours(ctx, m.st).Active(now):
		reason = "quiet hours (warnings only)"
	}
	if reason != "" {
		m.timeline(ctx, inc.ID, store.IncidentEvent{TS: now.UnixMilli(), Source: "notify", Kind: "notify.skip",
			Text: "No notification: " + reason})
		return
	}
	kind := "warn"
	if s.Severity == "bad" {
		kind = "down"
	}
	body := s.Body
	if why == "escalate" {
		if n, err := m.st.IncidentAlerts(ctx, inc.ID); err == nil && len(n) > 1 {
			body = strings.TrimSpace(fmt.Sprintf("%s\nGrouped with %d related alert(s) in incident #%d.", body, len(n)-1, inc.ID))
		}
	}
	m.send(ctx, inc, s.MonitorID, notify.Message{Kind: kind, Title: s.Title, Body: body, Status: map[string]string{"down": "down"}[kind]}, now)
	inc.NotifiedSeverity = s.Severity
}

// send dispatches to the channels of every alert in the incident.
func (m *Manager) send(ctx context.Context, inc *store.Incident, monitorID int64, msg notify.Message, now time.Time) {
	if m.notify == nil {
		return
	}
	ids := m.channels(ctx, inc.ID)
	msg.Incident, msg.Severity, msg.Time = inc.ID, inc.Severity, now
	if base := m.BaseURL(); base != "" {
		msg.Link = base + "/incidents/" + strconv.FormatInt(inc.ID, 10)
	}
	if monitorID > 0 {
		if mon, err := m.st.Monitor(ctx, monitorID); err == nil {
			msg.Monitor = mon.Name
		}
	}
	names := []string{}
	for _, id := range ids {
		if ch, err := m.st.Channel(ctx, id); err == nil && ch.Enabled {
			names = append(names, ch.Name)
		}
	}
	if len(names) == 0 {
		m.timeline(ctx, inc.ID, store.IncidentEvent{TS: now.UnixMilli(), Source: "notify", Kind: "notify.none",
			Text: "Not sent: no notification channel for \"" + msg.Title + "\""})
		return
	}
	m.timeline(ctx, inc.ID, store.IncidentEvent{TS: now.UnixMilli(), Source: "notify", Kind: "notify." + msg.Kind,
		Text: fmt.Sprintf("Sent \"%s\" to %s", msg.Title, strings.Join(names, ", "))})
	m.notify.Dispatch(context.WithoutCancel(ctx), ids, monitorID, msg)
}

// channels: each alert's monitor channels or rule channels, else defaults.
func (m *Manager) channels(ctx context.Context, incidentID int64) []int64 {
	alerts, _ := m.st.IncidentAlerts(ctx, incidentID)
	var ids []int64
	useDefault := false
	for _, a := range alerts {
		switch {
		case a.RuleID == 0 && a.MonitorID > 0:
			if mon, err := m.st.Monitor(ctx, a.MonitorID); err == nil {
				ids = append(ids, mon.Channels...)
			}
		case a.RuleID > 0:
			r, err := m.st.AlertRule(ctx, a.RuleID)
			if err == nil && len(r.Channels) > 0 {
				ids = append(ids, r.Channels...)
			} else {
				useDefault = true
			}
		}
	}
	if useDefault {
		ids = append(ids, m.notify.DefaultChannels(ctx)...)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (m *Manager) timeline(ctx context.Context, id int64, e store.IncidentEvent) {
	if _, err := m.st.AddIncidentEvents(ctx, id, []store.IncidentEvent{e}); err != nil {
		m.log.Warn("incident timeline", "incident", id, "err", err)
	}
}

// changed tells browsers an incident changed.
func (m *Manager) changed(inc store.Incident) {
	if m.pub != nil {
		m.pub.Publish("", "incident.update", inc)
	}
}

// Acknowledge marks an incident as seen: no more escalation messages.
func (m *Manager) Acknowledge(ctx context.Context, id int64, by string) (store.Incident, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inc, err := m.st.Incident(ctx, id)
	if err != nil {
		return inc, err
	}
	if inc.Status != "open" {
		return inc, nil
	}
	now := m.Now()
	inc.Status, inc.AckedBy, inc.AckedAt, inc.UpdatedAt = "acknowledged", by, now.UnixMilli(), now.UnixMilli()
	if inc, err = m.st.SaveIncident(ctx, inc); err != nil {
		return inc, err
	}
	m.timeline(ctx, id, store.IncidentEvent{TS: now.UnixMilli(), Source: "user", Kind: "incident.ack", Text: "Acknowledged by " + by})
	m.changed(inc)
	return inc, nil
}

// Silence mutes an incident's notifications for d (0 = unmute).
func (m *Manager) Silence(ctx context.Context, id int64, d time.Duration, by string) (store.Incident, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inc, err := m.st.Incident(ctx, id)
	if err != nil {
		return inc, err
	}
	now := m.Now()
	text := "Unmuted by " + by
	inc.SilencedUntil = 0
	if d > 0 {
		inc.SilencedUntil = now.Add(d).UnixMilli()
		text = "Silenced for " + shortDur(d) + " by " + by
	}
	inc.UpdatedAt = now.UnixMilli()
	if inc, err = m.st.SaveIncident(ctx, inc); err != nil {
		return inc, err
	}
	m.timeline(ctx, id, store.IncidentEvent{TS: now.UnixMilli(), Source: "user", Kind: "incident.silence", Text: text})
	m.changed(inc)
	return inc, nil
}

// Note adds a user's note to the timeline.
func (m *Manager) Note(ctx context.Context, id int64, text, by string) error {
	if _, err := m.st.Incident(ctx, id); err != nil {
		return err
	}
	m.timeline(ctx, id, store.IncidentEvent{TS: m.Now().UnixMilli(), Source: "user", Kind: "incident.note", Text: by + ": " + text})
	if inc, err := m.st.Incident(ctx, id); err == nil {
		m.changed(inc)
	}
	return nil
}

// Correlate rebuilds an incident's timeline and likely cause now.
func (m *Manager) Correlate(ctx context.Context, id int64) error {
	if m.Correlator == nil {
		return nil
	}
	mu, _ := m.corr.LoadOrStore(id, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	inc, err := m.st.Incident(ctx, id)
	if err != nil {
		return err
	}
	res, err := m.Correlator.Run(ctx, inc)
	if err != nil {
		return err
	}
	added, err := m.st.ReplaceCorrelated(ctx, id, res.Events)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, err := m.st.Incident(ctx, id) // re-read: Fire/Resolve may have changed it
	if err != nil {
		return err
	}
	changed := added || cur.LikelyCause != res.Cause.Title || cur.Summary != res.Summary
	cur.LikelyCause, cur.CauseDetail, cur.CauseEvidence, cur.Summary = res.Cause.Title, res.Cause.Detail, res.Cause.Evidence, res.Summary
	if _, err := m.st.SaveIncident(ctx, cur); err != nil {
		return err
	}
	if changed {
		m.changed(cur)
	}
	return nil
}

func (m *Manager) correlateAsync(id int64) {
	if m.Correlator == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := m.Correlate(ctx, id); err != nil {
			m.log.Warn("correlate incident", "incident", id, "err", err)
		}
	}()
}

// Run re-correlates open incidents every interval, so logs and metrics that
// arrive after the alert still reach the timeline.
func (m *Manager) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			open, err := m.st.OpenIncidents(ctx)
			if err != nil {
				continue
			}
			for _, inc := range open {
				if err := m.Correlate(ctx, inc.ID); err != nil && ctx.Err() == nil {
					m.log.Warn("correlate incident", "incident", inc.ID, "err", err)
				}
			}
		}
	}
}

func shortDur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		if s := int(d.Seconds()) % 60; s != 0 && d < 10*time.Minute {
			return fmt.Sprintf("%dm %ds", int(d.Minutes()), s)
		}
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		if mm := int(d.Minutes()) % 60; mm != 0 {
			return fmt.Sprintf("%dh %dm", int(d.Hours()), mm)
		}
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}
