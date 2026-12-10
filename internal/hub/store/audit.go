package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// AuditEntry records who did what to which target.
type AuditEntry struct {
	ID        int64  `json:"id"`
	TS        int64  `json:"ts"`
	UserID    int64  `json:"userId,omitempty"`
	UserEmail string `json:"userEmail"`
	IP        string `json:"ip"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Detail    string `json:"detail"`
	OK        bool   `json:"ok"`
}

// AddAudit appends to the audit log.
func (s *Store) AddAudit(ctx context.Context, e AuditEntry) error {
	if e.TS == 0 {
		e.TS = now()
	}
	_, err := s.W.ExecContext(ctx, `INSERT INTO audit_log (ts, user_id, user_email, ip, action, target, detail, ok) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.TS, nullInt(e.UserID), e.UserEmail, e.IP, e.Action, e.Target, e.Detail, e.OK)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// Audit returns the newest entries, before the given id when before > 0.
func (s *Store) Audit(ctx context.Context, limit int, before int64) ([]AuditEntry, error) {
	q := `SELECT id, ts, COALESCE(user_id, 0), user_email, ip, action, target, detail, ok FROM audit_log`
	args := []any{}
	if before > 0 {
		q += ` WHERE id < ?`
		args = append(args, before)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.UserID, &e.UserEmail, &e.IP, &e.Action, &e.Target, &e.Detail, &e.OK); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LogAlert fires when Pattern matches at least Threshold lines within
// WindowSec on matching containers.
type LogAlert struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	SystemID      string `json:"systemId"`      // "" = every server
	ContainerName string `json:"containerName"` // "" = every container
	Pattern       string `json:"pattern"`
	Threshold     int    `json:"threshold"`
	WindowSec     int    `json:"windowSec"`
	CooldownSec   int    `json:"cooldownSec"`
	Enabled       bool   `json:"enabled"`
	LastFiredAt   int64  `json:"lastFiredAt"`
	CreatedAt     int64  `json:"createdAt"`
}

const alertCols = `id, name, COALESCE(system_id, ''), container_name, pattern, threshold, window_sec, cooldown_sec, enabled, last_fired_at, created_at`

func scanAlert(row interface{ Scan(...any) error }) (LogAlert, error) {
	var a LogAlert
	err := row.Scan(&a.ID, &a.Name, &a.SystemID, &a.ContainerName, &a.Pattern, &a.Threshold, &a.WindowSec, &a.CooldownSec, &a.Enabled, &a.LastFiredAt, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// LogAlerts lists every rule.
func (s *Store) LogAlerts(ctx context.Context) ([]LogAlert, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+alertCols+` FROM log_alerts ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogAlert{}
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// LogAlert returns one rule.
func (s *Store) LogAlert(ctx context.Context, id int64) (LogAlert, error) {
	return scanAlert(s.R.QueryRowContext(ctx, `SELECT `+alertCols+` FROM log_alerts WHERE id = ?`, id))
}

// SaveLogAlert inserts (ID 0) or updates a rule and returns it.
func (s *Store) SaveLogAlert(ctx context.Context, a LogAlert) (LogAlert, error) {
	if a.ID == 0 {
		res, err := s.W.ExecContext(ctx, `INSERT INTO log_alerts (name, system_id, container_name, pattern, threshold, window_sec, cooldown_sec, enabled, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.Name, nullStr(a.SystemID), a.ContainerName, a.Pattern, a.Threshold, a.WindowSec, a.CooldownSec, a.Enabled, now())
		if err != nil {
			return a, err
		}
		a.ID, _ = res.LastInsertId()
	} else {
		res, err := s.W.ExecContext(ctx, `UPDATE log_alerts SET name = ?, system_id = ?, container_name = ?, pattern = ?, threshold = ?, window_sec = ?, cooldown_sec = ?, enabled = ? WHERE id = ?`,
			a.Name, nullStr(a.SystemID), a.ContainerName, a.Pattern, a.Threshold, a.WindowSec, a.CooldownSec, a.Enabled, a.ID)
		if err != nil {
			return a, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return a, ErrNotFound
		}
	}
	return s.LogAlert(ctx, a.ID)
}

// DeleteLogAlert removes a rule.
func (s *Store) DeleteLogAlert(ctx context.Context, id int64) error {
	_, err := s.W.ExecContext(ctx, `DELETE FROM log_alerts WHERE id = ?`, id)
	return err
}

// MarkLogAlertFired records when a rule last fired.
func (s *Store) MarkLogAlertFired(ctx context.Context, id, ts int64) error {
	_, err := s.W.ExecContext(ctx, `UPDATE log_alerts SET last_fired_at = ? WHERE id = ?`, ts, id)
	return err
}
