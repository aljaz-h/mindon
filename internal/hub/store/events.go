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
}

// AddEvent stores an event and returns it with its id.
func (s *Store) AddEvent(ctx context.Context, e Event) (Event, error) {
	if e.TS == 0 {
		e.TS = now()
	}
	if e.Severity == "" {
		e.Severity = "info"
	}
	res, err := s.W.ExecContext(ctx, `INSERT INTO events (ts, system_id, container_id, source, kind, severity, text) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.TS, nullStr(e.SystemID), nullInt(e.ContainerID), e.Source, e.Kind, e.Severity, e.Text)
	if err != nil {
		return e, err
	}
	e.ID, _ = res.LastInsertId()
	return e, nil
}

// RecentEvents returns the newest events, optionally for one system.
func (s *Store) RecentEvents(ctx context.Context, systemID string, limit int) ([]Event, error) {
	q := `SELECT id, ts, coalesce(system_id, ''), coalesce(container_id, 0), source, kind, severity, text FROM events`
	var args []any
	if systemID != "" {
		q += ` WHERE system_id = ?`
		args = append(args, systemID)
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
		if err := rows.Scan(&e.ID, &e.TS, &e.SystemID, &e.ContainerID, &e.Source, &e.Kind, &e.Severity, &e.Text); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func nullStr(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
func nullInt(i int64) sql.NullInt64   { return sql.NullInt64{Int64: i, Valid: i != 0} }
