package store

import (
	"context"
	"database/sql"
)

// Event is an entry in the recent-events feed.
type Event struct {
	ID          int64  `json:"id"`
	TS          int64  `json:"ts"`
	SystemID    string `json:"systemId,omitempty"`
	ContainerID int64  `json:"containerId,omitempty"`
	Source      string `json:"source"`
	Kind        string `json:"kind"`
	Severity    string `json:"severity"`
	Text        string `json:"text"`
	// Ref is optional JSON with details (e.g. the log line behind an alert).
	Ref string `json:"ref,omitempty"`
}

// AddEvent stores an event and returns it with its id.
func (s *Store) AddEvent(ctx context.Context, e Event) (Event, error) {
	if e.TS == 0 {
		e.TS = now()
	}
	if e.Severity == "" {
		e.Severity = "info"
	}
	ref := e.Ref
	if ref == "" {
		ref = "{}"
	}
	res, err := s.W.ExecContext(ctx, `INSERT INTO events (ts, system_id, container_id, source, kind, severity, text, ref_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.TS, nullStr(e.SystemID), nullInt(e.ContainerID), e.Source, e.Kind, e.Severity, e.Text, ref)
	if err != nil {
		return e, err
	}
	e.ID, _ = res.LastInsertId()
	return e, nil
}

// RecentEvents returns the newest events, optionally for one system.
func (s *Store) RecentEvents(ctx context.Context, systemID string, limit int) ([]Event, error) {
	return s.Events(ctx, EventFilter{SystemID: systemID}, limit)
}

// EventFilter narrows Events; empty fields match everything.
type EventFilter struct {
	SystemID    string
	ContainerID int64
	Kind        string
	Source      string
	Ref         string // exact ref_json
	Since       int64  // unix ms, inclusive
	Until       int64  // unix ms, inclusive; 0 = no limit
}

// Events returns the newest events matching f.
func (s *Store) Events(ctx context.Context, f EventFilter, limit int) ([]Event, error) {
	q := `SELECT id, ts, coalesce(system_id, ''), coalesce(container_id, 0), source, kind, severity, text, ref_json FROM events WHERE 1=1`
	var args []any
	if f.SystemID != "" {
		q += ` AND system_id = ?`
		args = append(args, f.SystemID)
	}
	if f.ContainerID != 0 {
		q += ` AND container_id = ?`
		args = append(args, f.ContainerID)
	}
	if f.Kind != "" {
		q += ` AND kind = ?`
		args = append(args, f.Kind)
	}
	if f.Source != "" {
		q += ` AND source = ?`
		args = append(args, f.Source)
	}
	if f.Ref != "" {
		q += ` AND ref_json = ?`
		args = append(args, f.Ref)
	}
	if f.Since != 0 {
		q += ` AND ts >= ?`
		args = append(args, f.Since)
	}
	if f.Until != 0 {
		q += ` AND ts <= ?`
		args = append(args, f.Until)
	}
	q += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.TS, &e.SystemID, &e.ContainerID, &e.Source, &e.Kind, &e.Severity, &e.Text, &e.Ref); err != nil {
			return nil, err
		}
		if e.Ref == "{}" {
			e.Ref = ""
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func nullStr(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
func nullInt(i int64) sql.NullInt64   { return sql.NullInt64{Int64: i, Valid: i != 0} }
