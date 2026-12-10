package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// AlertRule is a threshold rule: Metric Operator Threshold for ForSec, on all
// or one system, container or monitor.
type AlertRule struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Scope         string  `json:"scope"` // system, container, monitor
	SystemID      string  `json:"systemId"`
	ContainerName string  `json:"containerName"`
	MonitorID     int64   `json:"monitorId"`
	Metric        string  `json:"metric"`
	Operator      string  `json:"operator"`
	Threshold     float64 `json:"threshold"`
	ForSec        int     `json:"forSec"`
	Severity      string  `json:"severity"`
	Enabled       bool    `json:"enabled"`
	Channels      []int64 `json:"channels"`
	Builtin       string  `json:"builtin,omitempty"`
	CreatedAt     int64   `json:"createdAt"`
}

const ruleCols = `id, name, scope, system_id, container_name, monitor_id, metric, operator, threshold, for_sec, severity, enabled, channels_json, builtin, created_at`

func scanRule(sc interface{ Scan(...any) error }) (AlertRule, error) {
	var r AlertRule
	var ch string
	err := sc.Scan(&r.ID, &r.Name, &r.Scope, &r.SystemID, &r.ContainerName, &r.MonitorID, &r.Metric, &r.Operator, &r.Threshold,
		&r.ForSec, &r.Severity, &r.Enabled, &ch, &r.Builtin, &r.CreatedAt)
	_ = json.Unmarshal([]byte(ch), &r.Channels)
	r.Channels = nonNilIDs(r.Channels)
	return r, err
}

// AlertRules lists every rule.
func (s *Store) AlertRules(ctx context.Context) ([]AlertRule, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+ruleCols+` FROM alert_rules ORDER BY scope, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlertRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AlertRule returns one rule.
func (s *Store) AlertRule(ctx context.Context, id int64) (AlertRule, error) {
	r, err := scanRule(s.W.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM alert_rules WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// SaveAlertRule inserts (ID 0) or updates a rule.
func (s *Store) SaveAlertRule(ctx context.Context, r AlertRule) (AlertRule, error) {
	ch, _ := json.Marshal(nonNilIDs(r.Channels))
	if r.ID == 0 {
		if r.CreatedAt == 0 {
			r.CreatedAt = now()
		}
		res, err := s.W.ExecContext(ctx, `INSERT INTO alert_rules (name, scope, system_id, container_name, monitor_id, metric, operator, threshold,
			for_sec, severity, enabled, channels_json, builtin, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.Name, r.Scope, r.SystemID, r.ContainerName, r.MonitorID, r.Metric, r.Operator, r.Threshold, r.ForSec, r.Severity, r.Enabled, string(ch), r.Builtin, r.CreatedAt)
		if err != nil {
			return r, err
		}
		r.ID, _ = res.LastInsertId()
		return s.AlertRule(ctx, r.ID)
	}
	res, err := s.W.ExecContext(ctx, `UPDATE alert_rules SET name = ?, scope = ?, system_id = ?, container_name = ?, monitor_id = ?, metric = ?,
		operator = ?, threshold = ?, for_sec = ?, severity = ?, enabled = ?, channels_json = ? WHERE id = ?`,
		r.Name, r.Scope, r.SystemID, r.ContainerName, r.MonitorID, r.Metric, r.Operator, r.Threshold, r.ForSec, r.Severity, r.Enabled, string(ch), r.ID)
	if err != nil {
		return r, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return r, ErrNotFound
	}
	return s.AlertRule(ctx, r.ID)
}

// DeleteAlertRule removes a rule; its alerts keep their history.
func (s *Store) DeleteAlertRule(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM alert_rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Alert is one firing of a rule on one subject.
type Alert struct {
	ID            int64    `json:"id"`
	RuleID        int64    `json:"ruleId"`
	RuleName      string   `json:"ruleName"`
	Subject       string   `json:"subject"`
	SystemID      string   `json:"systemId"`
	ContainerName string   `json:"containerName"`
	MonitorID     int64    `json:"monitorId"`
	Severity      string   `json:"severity"`
	State         string   `json:"state"`
	StartedAt     int64    `json:"startedAt"`
	ResolvedAt    int64    `json:"resolvedAt"`
	Value         *float64 `json:"value"`
	Text          string   `json:"text"`
	Flapping      bool     `json:"flapping"`
	Silenced      bool     `json:"silenced"`
	IncidentID    int64    `json:"incidentId"`
}

const firingCols = `id, COALESCE(rule_id, 0), rule_name, subject, system_id, container_name, monitor_id, severity, state, started_at, resolved_at,
	value, text, flapping, silenced, COALESCE(incident_id, 0)`

func (s *Store) alerts(ctx context.Context, where string, args ...any) ([]Alert, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+firingCols+` FROM alerts `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		var v sql.NullFloat64
		if err := rows.Scan(&a.ID, &a.RuleID, &a.RuleName, &a.Subject, &a.SystemID, &a.ContainerName, &a.MonitorID, &a.Severity, &a.State,
			&a.StartedAt, &a.ResolvedAt, &v, &a.Text, &a.Flapping, &a.Silenced, &a.IncidentID); err != nil {
			return nil, err
		}
		if v.Valid {
			a.Value = &v.Float64
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// FiringAlerts returns every alert that hasn't resolved.
func (s *Store) FiringAlerts(ctx context.Context) ([]Alert, error) {
	return s.alerts(ctx, `WHERE state = 'firing' ORDER BY started_at`)
}

// IncidentAlerts returns an incident's alerts, oldest first.
func (s *Store) IncidentAlerts(ctx context.Context, incidentID int64) ([]Alert, error) {
	return s.alerts(ctx, `WHERE incident_id = ? ORDER BY started_at`, incidentID)
}

// AlertsSince returns alerts that started in [from, to], oldest first.
func (s *Store) AlertsSince(ctx context.Context, from, to int64) ([]Alert, error) {
	return s.alerts(ctx, `WHERE started_at BETWEEN ? AND ? ORDER BY started_at`, from, to)
}

// SaveAlert inserts (ID 0) or updates an alert.
func (s *Store) SaveAlert(ctx context.Context, a Alert) (Alert, error) {
	if a.ID == 0 {
		res, err := s.W.ExecContext(ctx, `INSERT INTO alerts (rule_id, rule_name, subject, system_id, container_name, monitor_id, severity, state,
			started_at, resolved_at, value, text, flapping, silenced, incident_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			nullInt(a.RuleID), a.RuleName, a.Subject, a.SystemID, a.ContainerName, a.MonitorID, a.Severity, a.State, a.StartedAt, a.ResolvedAt,
			nullFloat(a.Value), truncateStr(a.Text, 500), a.Flapping, a.Silenced, nullInt(a.IncidentID))
		if err != nil {
			return a, err
		}
		a.ID, _ = res.LastInsertId()
		return a, nil
	}
	_, err := s.W.ExecContext(ctx, `UPDATE alerts SET state = ?, resolved_at = ?, value = ?, text = ?, flapping = ?, silenced = ?, incident_id = ?,
		severity = ? WHERE id = ?`, a.State, a.ResolvedAt, nullFloat(a.Value), truncateStr(a.Text, 500), a.Flapping, a.Silenced, nullInt(a.IncidentID), a.Severity, a.ID)
	return a, err
}

// Incident groups related alerts and their timeline.
type Incident struct {
	ID               int64    `json:"id"`
	Title            string   `json:"title"`
	Status           string   `json:"status"` // open, acknowledged, resolved
	Severity         string   `json:"severity"`
	StartedAt        int64    `json:"startedAt"`
	UpdatedAt        int64    `json:"updatedAt"`
	ResolvedAt       int64    `json:"resolvedAt"`
	AckedBy          string   `json:"ackedBy"`
	AckedAt          int64    `json:"ackedAt"`
	SilencedUntil    int64    `json:"silencedUntil"`
	RootMonitorID    int64    `json:"rootMonitorId"`
	SystemID         string   `json:"systemId"`
	ContainerName    string   `json:"containerName"`
	Summary          string   `json:"summary"`
	LikelyCause      string   `json:"likelyCause"`
	CauseDetail      string   `json:"causeDetail"`
	CauseEvidence    []string `json:"causeEvidence"`
	NotifiedSeverity string   `json:"notifiedSeverity"`
	LastAlertAt      int64    `json:"lastAlertAt"`
}

const incidentCols = `id, title, status, severity, started_at, updated_at, resolved_at, acked_by, acked_at, silenced_until, root_monitor_id,
	system_id, container_name, summary, likely_cause, cause_detail, cause_evidence, notified_severity, last_alert_at`

func (s *Store) incidents(ctx context.Context, where string, args ...any) ([]Incident, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Incident{}
	for rows.Next() {
		var i Incident
		var ev string
		if err := rows.Scan(&i.ID, &i.Title, &i.Status, &i.Severity, &i.StartedAt, &i.UpdatedAt, &i.ResolvedAt, &i.AckedBy, &i.AckedAt,
			&i.SilencedUntil, &i.RootMonitorID, &i.SystemID, &i.ContainerName, &i.Summary, &i.LikelyCause, &i.CauseDetail, &ev,
			&i.NotifiedSeverity, &i.LastAlertAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(ev), &i.CauseEvidence)
		if i.CauseEvidence == nil {
			i.CauseEvidence = []string{}
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// OpenIncidents returns unresolved incidents, oldest first.
func (s *Store) OpenIncidents(ctx context.Context) ([]Incident, error) {
	return s.incidents(ctx, `WHERE status != 'resolved' ORDER BY started_at`)
}

// Incidents returns the newest incidents; status "" means any.
func (s *Store) Incidents(ctx context.Context, status string, limit int) ([]Incident, error) {
	if status != "" {
		return s.incidents(ctx, `WHERE status = ? ORDER BY started_at DESC LIMIT ?`, status, limit)
	}
	return s.incidents(ctx, `ORDER BY (status = 'resolved'), started_at DESC LIMIT ?`, limit)
}

// Incident returns one incident.
func (s *Store) Incident(ctx context.Context, id int64) (Incident, error) {
	list, err := s.incidents(ctx, `WHERE id = ?`, id)
	if err != nil {
		return Incident{}, err
	}
	if len(list) == 0 {
		return Incident{}, ErrNotFound
	}
	return list[0], nil
}

// SaveIncident inserts (ID 0) or updates an incident.
func (s *Store) SaveIncident(ctx context.Context, i Incident) (Incident, error) {
	if i.CauseEvidence == nil {
		i.CauseEvidence = []string{}
	}
	ev, _ := json.Marshal(i.CauseEvidence)
	if i.UpdatedAt == 0 {
		i.UpdatedAt = now()
	}
	if i.ID == 0 {
		res, err := s.W.ExecContext(ctx, `INSERT INTO incidents (title, status, severity, started_at, updated_at, resolved_at, acked_by, acked_at,
			silenced_until, root_monitor_id, system_id, container_name, summary, likely_cause, cause_detail, cause_evidence, notified_severity, last_alert_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			i.Title, i.Status, i.Severity, i.StartedAt, i.UpdatedAt, i.ResolvedAt, i.AckedBy, i.AckedAt, i.SilencedUntil, i.RootMonitorID,
			i.SystemID, i.ContainerName, i.Summary, i.LikelyCause, i.CauseDetail, string(ev), i.NotifiedSeverity, i.LastAlertAt)
		if err != nil {
			return i, fmt.Errorf("insert incident: %w", err)
		}
		i.ID, _ = res.LastInsertId()
		return i, nil
	}
	_, err := s.W.ExecContext(ctx, `UPDATE incidents SET title = ?, status = ?, severity = ?, updated_at = ?, resolved_at = ?, acked_by = ?, acked_at = ?,
		silenced_until = ?, root_monitor_id = ?, system_id = ?, container_name = ?, summary = ?, likely_cause = ?, cause_detail = ?, cause_evidence = ?,
		notified_severity = ?, last_alert_at = ? WHERE id = ?`,
		i.Title, i.Status, i.Severity, i.UpdatedAt, i.ResolvedAt, i.AckedBy, i.AckedAt, i.SilencedUntil, i.RootMonitorID, i.SystemID, i.ContainerName,
		i.Summary, i.LikelyCause, i.CauseDetail, string(ev), i.NotifiedSeverity, i.LastAlertAt, i.ID)
	return i, err
}

// CountOpenIncidents counts unresolved incidents.
func (s *Store) CountOpenIncidents(ctx context.Context) (int, error) {
	var n int
	err := s.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM incidents WHERE status != 'resolved'`).Scan(&n)
	return n, err
}

// IncidentEvent is one entry on an incident's timeline.
type IncidentEvent struct {
	ID         int64  `json:"id"`
	IncidentID int64  `json:"incidentId"`
	TS         int64  `json:"ts"`
	Source     string `json:"source"` // metrics, container, logs, uptime, alert, user, notify
	Kind       string `json:"kind"`
	Text       string `json:"text"`
	Detail     string `json:"detail,omitempty"`
	Ref        string `json:"ref,omitempty"`
}

// AddIncidentEvents stores timeline entries, skipping exact duplicates. It
// returns how many were new.
func (s *Store) AddIncidentEvents(ctx context.Context, incidentID int64, evs []IncidentEvent) (int, error) {
	added := 0
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		for _, e := range evs {
			ref := e.Ref
			if ref == "" {
				ref = "{}"
			}
			res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incident_events (incident_id, ts, source, kind, text, detail, ref_json)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, incidentID, e.TS, e.Source, e.Kind, truncateStr(e.Text, 500), truncateStr(e.Detail, 4000), ref)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			added += int(n)
		}
		return nil
	})
	return added, err
}

// IncidentEvents returns an incident's timeline, oldest first.
func (s *Store) IncidentEvents(ctx context.Context, incidentID int64) ([]IncidentEvent, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, incident_id, ts, source, kind, text, detail, ref_json FROM incident_events
		WHERE incident_id = ? ORDER BY ts, id`, incidentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IncidentEvent{}
	for rows.Next() {
		var e IncidentEvent
		if err := rows.Scan(&e.ID, &e.IncidentID, &e.TS, &e.Source, &e.Kind, &e.Text, &e.Detail, &e.Ref); err != nil {
			return nil, err
		}
		if e.Ref == "{}" {
			e.Ref = ""
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Silence mutes notifications for matching alerts until EndsAt. Empty
// fields match anything; a silence on a system covers its containers and
// the monitors linked to it.
type Silence struct {
	ID            int64  `json:"id"`
	SystemID      string `json:"systemId"`
	ContainerName string `json:"containerName"`
	MonitorID     int64  `json:"monitorId"`
	RuleID        int64  `json:"ruleId"`
	StartsAt      int64  `json:"startsAt"`
	EndsAt        int64  `json:"endsAt"`
	Reason        string `json:"reason"`
	CreatedBy     string `json:"createdBy"`
	CreatedAt     int64  `json:"createdAt"`
}

// Matches reports whether the silence covers an alert at time t (unix ms).
func (x Silence) Matches(a Alert, t int64) bool {
	if t < x.StartsAt || t >= x.EndsAt {
		return false
	}
	return (x.SystemID == "" || x.SystemID == a.SystemID) &&
		(x.ContainerName == "" || x.ContainerName == a.ContainerName) &&
		(x.MonitorID == 0 || x.MonitorID == a.MonitorID) &&
		(x.RuleID == 0 || x.RuleID == a.RuleID)
}

// Silences returns silences that haven't ended by t.
func (s *Store) Silences(ctx context.Context, t int64) ([]Silence, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, system_id, container_name, monitor_id, rule_id, starts_at, ends_at, reason, created_by, created_at
		FROM silences WHERE ends_at > ? ORDER BY ends_at`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Silence{}
	for rows.Next() {
		var x Silence
		if err := rows.Scan(&x.ID, &x.SystemID, &x.ContainerName, &x.MonitorID, &x.RuleID, &x.StartsAt, &x.EndsAt, &x.Reason, &x.CreatedBy, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// AddSilence stores a silence.
func (s *Store) AddSilence(ctx context.Context, x Silence) (Silence, error) {
	if x.CreatedAt == 0 {
		x.CreatedAt = now()
	}
	res, err := s.W.ExecContext(ctx, `INSERT INTO silences (system_id, container_name, monitor_id, rule_id, starts_at, ends_at, reason, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, x.SystemID, x.ContainerName, x.MonitorID, x.RuleID, x.StartsAt, x.EndsAt, x.Reason, x.CreatedBy, x.CreatedAt)
	if err != nil {
		return x, err
	}
	x.ID, _ = res.LastInsertId()
	return x, nil
}

// EndSilence ends a silence now.
func (s *Store) EndSilence(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `UPDATE silences SET ends_at = ? WHERE id = ? AND ends_at > ?`, now(), id, now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneIncidents drops resolved incidents and alerts older than the cutoff
// (unix ms), with their timelines.
func (s *Store) PruneIncidents(ctx context.Context, before int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM alerts WHERE state = 'resolved' AND resolved_at < ?`, before); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM incidents WHERE status = 'resolved' AND resolved_at < ?`, before); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM silences WHERE ends_at < ?`, before)
		return err
	})
}

// CorrelatedPrefix marks timeline entries the correlator owns: they are
// rebuilt on every run, so values that change (a memory peak) don't pile up.
const CorrelatedPrefix = "c."

// ReplaceCorrelated swaps an incident's correlator entries for evs (whose
// kinds must start with CorrelatedPrefix). It reports whether anything
// changed.
func (s *Store) ReplaceCorrelated(ctx context.Context, incidentID int64, evs []IncidentEvent) (bool, error) {
	key := func(e IncidentEvent) string {
		return fmt.Sprintf("%d|%s|%s|%s|%s|%s", e.TS, e.Source, e.Kind, truncateStr(e.Text, 500), truncateStr(e.Detail, 4000), e.Ref)
	}
	changed := false
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT ts, source, kind, text, detail, ref_json FROM incident_events WHERE incident_id = ? AND kind LIKE 'c.%'`, incidentID)
		if err != nil {
			return err
		}
		old := map[string]bool{}
		for rows.Next() {
			var e IncidentEvent
			if err := rows.Scan(&e.TS, &e.Source, &e.Kind, &e.Text, &e.Detail, &e.Ref); err != nil {
				rows.Close()
				return err
			}
			if e.Ref == "{}" {
				e.Ref = ""
			}
			old[key(e)] = true
		}
		rows.Close()
		next := map[string]bool{}
		for _, e := range evs {
			next[key(e)] = true
		}
		if len(old) == len(next) {
			same := true
			for k := range next {
				if !old[k] {
					same = false
					break
				}
			}
			if same {
				return nil
			}
		}
		changed = true
		if _, err := tx.ExecContext(ctx, `DELETE FROM incident_events WHERE incident_id = ? AND kind LIKE 'c.%'`, incidentID); err != nil {
			return err
		}
		for _, e := range evs {
			ref := e.Ref
			if ref == "" {
				ref = "{}"
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incident_events (incident_id, ts, source, kind, text, detail, ref_json)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, incidentID, e.TS, e.Source, e.Kind, truncateStr(e.Text, 500), truncateStr(e.Detail, 4000), ref); err != nil {
				return err
			}
		}
		return nil
	})
	return changed, err
}
