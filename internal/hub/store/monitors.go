package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Monitor statuses.
const (
	MonitorPending     = "pending"
	MonitorUp          = "up"
	MonitorDown        = "down"
	MonitorMaintenance = "maintenance"
	MonitorPaused      = "paused"
)

// Monitor is an uptime check and its current state.
type Monitor struct {
	ID               int64           `json:"id"`
	Name             string          `json:"name"`
	Type             string          `json:"type"`
	Config           json.RawMessage `json:"config"`
	IntervalSec      int             `json:"intervalSec"`
	RetryIntervalSec int             `json:"retryIntervalSec"`
	Retries          int             `json:"retries"`
	TimeoutSec       int             `json:"timeoutSec"`
	Enabled          bool            `json:"enabled"`
	Group            string          `json:"group"`
	Tags             []string        `json:"tags"`
	SystemID         string          `json:"systemId"`
	ContainerName    string          `json:"containerName"`
	PushToken        string          `json:"pushToken,omitempty"`
	Channels         []int64         `json:"channels"`

	Status        string   `json:"status"`
	FailCount     int      `json:"failCount"`
	Notified      string   `json:"notified"`
	LastCheckAt   int64    `json:"lastCheckAt"`
	LastChangeAt  int64    `json:"lastChangeAt"`
	LastLatencyMS *float64 `json:"lastLatencyMs"`
	LastMsg       string   `json:"lastMsg"`
	CertExpiresAt int64    `json:"certExpiresAt"`
	CreatedAt     int64    `json:"createdAt"`
}

// MonitorState is what a check changes.
type MonitorState struct {
	Status        string
	FailCount     int
	Notified      string
	LastCheckAt   int64
	LastChangeAt  int64
	LastLatencyMS *float64
	LastMsg       string
	CertExpiresAt int64
}

const monitorCols = `id, name, type, config_json, interval_sec, retry_interval_sec, retries, timeout_sec, enabled, group_name, tags,
	COALESCE(system_id, ''), container_name, COALESCE(push_token, ''), status, fail_count, notified, last_check_at, last_change_at,
	last_latency_ms, last_msg, cert_expires_at, created_at`

func scanMonitor(row interface{ Scan(...any) error }) (Monitor, error) {
	var m Monitor
	var cfg, tags string
	var lat sql.NullFloat64
	err := row.Scan(&m.ID, &m.Name, &m.Type, &cfg, &m.IntervalSec, &m.RetryIntervalSec, &m.Retries, &m.TimeoutSec, &m.Enabled,
		&m.Group, &tags, &m.SystemID, &m.ContainerName, &m.PushToken, &m.Status, &m.FailCount, &m.Notified, &m.LastCheckAt, &m.LastChangeAt,
		&lat, &m.LastMsg, &m.CertExpiresAt, &m.CreatedAt)
	if err != nil {
		return m, err
	}
	m.Config = json.RawMessage(cfg)
	m.Tags = splitList(tags)
	if lat.Valid {
		v := lat.Float64
		m.LastLatencyMS = &v
	}
	return m, nil
}

// Monitors lists every monitor with its channels, by group and name.
func (s *Store) Monitors(ctx context.Context) ([]Monitor, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+monitorCols+` FROM monitors ORDER BY group_name COLLATE NOCASE, name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Monitor{}
	for rows.Next() {
		m, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	chans, err := s.monitorChannels(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Channels = nonNilIDs(chans[out[i].ID])
	}
	return out, nil
}

// Monitor returns one monitor; sql.ErrNoRows when missing.
func (s *Store) Monitor(ctx context.Context, id int64) (Monitor, error) {
	m, err := scanMonitor(s.R.QueryRowContext(ctx, `SELECT `+monitorCols+` FROM monitors WHERE id = ?`, id))
	if err != nil {
		return m, err
	}
	chans, err := s.monitorChannels(ctx)
	m.Channels = nonNilIDs(chans[id])
	return m, err
}

// MonitorByPushToken finds a push monitor.
func (s *Store) MonitorByPushToken(ctx context.Context, token string) (Monitor, error) {
	return scanMonitor(s.R.QueryRowContext(ctx, `SELECT `+monitorCols+` FROM monitors WHERE push_token = ? AND type = 'push'`, token))
}

func (s *Store) monitorChannels(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT monitor_id, channel_id FROM monitor_channels ORDER BY channel_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var m, c int64
		if err := rows.Scan(&m, &c); err != nil {
			return nil, err
		}
		out[m] = append(out[m], c)
	}
	return out, rows.Err()
}

// SaveMonitor creates (ID 0) or updates a monitor's settings and channels.
// Changing settings resets the state to pending so the next check decides.
func (s *Store) SaveMonitor(ctx context.Context, m Monitor) (Monitor, error) {
	cfg := string(m.Config)
	if cfg == "" {
		cfg = "{}"
	}
	tags := joinList(m.Tags)
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		push := sql.NullString{String: m.PushToken, Valid: m.PushToken != ""}
		if m.ID == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO monitors (name, type, config_json, interval_sec, retry_interval_sec, retries, timeout_sec,
				enabled, group_name, tags, system_id, container_name, push_token, status, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				m.Name, m.Type, cfg, m.IntervalSec, m.RetryIntervalSec, m.Retries, m.TimeoutSec, m.Enabled, m.Group, tags,
				nullStr(m.SystemID), m.ContainerName, push, initialStatus(m.Enabled), now())
			if err != nil {
				return err
			}
			m.ID, _ = res.LastInsertId()
		} else {
			res, err := tx.ExecContext(ctx, `UPDATE monitors SET name = ?, type = ?, config_json = ?, interval_sec = ?, retry_interval_sec = ?,
				retries = ?, timeout_sec = ?, enabled = ?, group_name = ?, tags = ?, system_id = ?, container_name = ?, push_token = ?,
				status = CASE WHEN ? THEN (CASE WHEN status = 'paused' THEN 'pending' ELSE status END) ELSE 'paused' END,
				fail_count = 0
				WHERE id = ?`,
				m.Name, m.Type, cfg, m.IntervalSec, m.RetryIntervalSec, m.Retries, m.TimeoutSec, m.Enabled, m.Group, tags,
				nullStr(m.SystemID), m.ContainerName, push, m.Enabled, m.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return sql.ErrNoRows
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM monitor_channels WHERE monitor_id = ?`, m.ID); err != nil {
			return err
		}
		for _, c := range m.Channels {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO monitor_channels (monitor_id, channel_id)
				SELECT ?, id FROM notification_channels WHERE id = ?`, m.ID, c); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return m, fmt.Errorf("save monitor: %w", err)
	}
	return s.Monitor(ctx, m.ID)
}

func initialStatus(enabled bool) string {
	if enabled {
		return MonitorPending
	}
	return MonitorPaused
}

// DeleteMonitor removes a monitor and its history.
func (s *Store) DeleteMonitor(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM monitors WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetMonitorEnabled pauses or resumes a monitor.
func (s *Store) SetMonitorEnabled(ctx context.Context, id int64, on bool) error {
	_, err := s.W.ExecContext(ctx, `UPDATE monitors SET enabled = ?, fail_count = 0, status = ?, last_change_at = ? WHERE id = ?`,
		on, initialStatus(on), now(), id)
	return err
}

// CheckRecord is one finished check.
type CheckRecord struct {
	TS        int64    `json:"ts"`
	OK        bool     `json:"ok"`
	LatencyMS *float64 `json:"latencyMs"`
	Msg       string   `json:"msg"`
	// Maint marks checks during maintenance: kept, but not counted as down.
	Maint bool `json:"maint,omitempty"`
}

// RecordCheck stores a check, updates the hourly and daily counters and the
// monitor's state in one transaction.
func (s *Store) RecordCheck(ctx context.Context, id int64, c CheckRecord, st MonitorState) error {
	hour := time.UnixMilli(c.TS).UTC().Truncate(time.Hour).UnixMilli()
	day := time.UnixMilli(c.TS).UTC().Format("2006-01-02")
	up, down, maint := 0, 0, 0
	switch {
	case c.Maint:
		maint = 1
	case c.OK:
		up = 1
	default:
		down = 1
	}
	lat, latN := 0.0, 0
	if c.LatencyMS != nil && c.OK {
		lat, latN = *c.LatencyMS, 1
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO monitor_checks (monitor_id, ts, ok, latency_ms, msg) VALUES (?, ?, ?, ?, ?)`,
			id, c.TS, c.OK, nullFloat(c.LatencyMS), truncateStr(c.Msg, 500)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO monitor_hourly (monitor_id, ts, up, down, maint, latency_sum, latency_n, latency_max)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(monitor_id, ts) DO UPDATE SET up = up + excluded.up, down = down + excluded.down, maint = maint + excluded.maint,
			  latency_sum = latency_sum + excluded.latency_sum, latency_n = latency_n + excluded.latency_n,
			  latency_max = MAX(latency_max, excluded.latency_max)`,
			id, hour, up, down, maint, lat, latN, lat); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO monitor_daily (monitor_id, day, up, down, maint, latency_sum, latency_n)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(monitor_id, day) DO UPDATE SET up = up + excluded.up, down = down + excluded.down, maint = maint + excluded.maint,
			  latency_sum = latency_sum + excluded.latency_sum, latency_n = latency_n + excluded.latency_n`,
			id, day, up, down, maint, lat, latN); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE monitors SET status = ?, fail_count = ?, notified = ?, last_check_at = ?, last_change_at = ?,
			last_latency_ms = ?, last_msg = ?, cert_expires_at = CASE WHEN ? > 0 THEN ? ELSE cert_expires_at END WHERE id = ?`,
			st.Status, st.FailCount, st.Notified, st.LastCheckAt, st.LastChangeAt, nullFloat(st.LastLatencyMS), truncateStr(st.LastMsg, 500),
			st.CertExpiresAt, st.CertExpiresAt, id)
		return err
	})
}

// UptimeStats are uptime percentages (nil with no data) and average latency.
type UptimeStats struct {
	Uptime24h  *float64 `json:"uptime24h"`
	Uptime30d  *float64 `json:"uptime30d"`
	Latency24h *float64 `json:"latency24h"`
}

// MonitorStats returns uptime and latency per monitor.
func (s *Store) MonitorStats(ctx context.Context, at time.Time) (map[int64]UptimeStats, error) {
	out := map[int64]UptimeStats{}
	q := func(since int64, fn func(id int64, up, down int64, latSum float64, latN int64)) error {
		rows, err := s.R.QueryContext(ctx, `SELECT monitor_id, SUM(up), SUM(down), SUM(latency_sum), SUM(latency_n)
			FROM monitor_hourly WHERE ts >= ? GROUP BY monitor_id`, since)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, up, down, n int64
			var sum float64
			if err := rows.Scan(&id, &up, &down, &sum, &n); err != nil {
				return err
			}
			fn(id, up, down, sum, n)
		}
		return rows.Err()
	}
	err := q(at.Add(-24*time.Hour).Truncate(time.Hour).UnixMilli(), func(id, up, down int64, sum float64, n int64) {
		st := out[id]
		st.Uptime24h = pctOf(up, down)
		if n > 0 {
			v := sum / float64(n)
			st.Latency24h = &v
		}
		out[id] = st
	})
	if err != nil {
		return nil, err
	}
	err = q(at.Add(-30*24*time.Hour).Truncate(time.Hour).UnixMilli(), func(id, up, down int64, _ float64, _ int64) {
		st := out[id]
		st.Uptime30d = pctOf(up, down)
		out[id] = st
	})
	return out, err
}

func pctOf(up, down int64) *float64 {
	if up+down == 0 {
		return nil
	}
	v := float64(up) / float64(up+down) * 100
	return &v
}

// LatencyPoint is one point of a monitor's latency chart.
type LatencyPoint struct {
	TS   int64    `json:"ts"`
	Avg  *float64 `json:"avg"`
	Max  *float64 `json:"max"`
	Up   int64    `json:"up"`
	Down int64    `json:"down"`
}

// MonitorSeries returns raw checks for ranges up to 24h, hourly buckets
// beyond.
func (s *Store) MonitorSeries(ctx context.Context, id int64, since time.Time) ([]LatencyPoint, error) {
	out := []LatencyPoint{}
	if span := time.Since(since); span <= 25*time.Hour {
		// Raw checks, averaged into at most ~300 buckets so a 24h chart of a
		// 20s monitor stays readable.
		bucket := max(int64(span/time.Millisecond)/300, 1)
		rows, err := s.R.QueryContext(ctx, `SELECT ts, ok, latency_ms FROM monitor_checks WHERE monitor_id = ? AND ts >= ? ORDER BY ts`, id, since.UnixMilli())
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var cur *LatencyPoint
		var sum float64
		var n int
		flush := func() {
			if cur == nil {
				return
			}
			if n > 0 {
				avg := sum / float64(n)
				cur.Avg = &avg
			}
			out = append(out, *cur)
		}
		for rows.Next() {
			var ts int64
			var ok bool
			var lat sql.NullFloat64
			if err := rows.Scan(&ts, &ok, &lat); err != nil {
				return nil, err
			}
			b := ts - ts%bucket
			if cur == nil || cur.TS != b {
				flush()
				cur, sum, n = &LatencyPoint{TS: b}, 0, 0
			}
			if !ok {
				cur.Down++
				continue
			}
			cur.Up++
			if lat.Valid {
				sum += lat.Float64
				n++
				if cur.Max == nil || lat.Float64 > *cur.Max {
					v := lat.Float64
					cur.Max = &v
				}
			}
		}
		flush()
		return out, rows.Err()
	}
	rows, err := s.R.QueryContext(ctx, `SELECT ts, up, down, latency_sum, latency_n, latency_max FROM monitor_hourly
		WHERE monitor_id = ? AND ts >= ? ORDER BY ts`, id, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p LatencyPoint
		var sum, mx float64
		var n int64
		if err := rows.Scan(&p.TS, &p.Up, &p.Down, &sum, &n, &mx); err != nil {
			return nil, err
		}
		if n > 0 {
			avg := sum / float64(n)
			p.Avg, p.Max = &avg, &mx
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RecentChecks returns the newest checks of a monitor.
func (s *Store) RecentChecks(ctx context.Context, id int64, limit int) ([]CheckRecord, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT ts, ok, latency_ms, msg FROM monitor_checks WHERE monitor_id = ? ORDER BY ts DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CheckRecord{}
	for rows.Next() {
		var c CheckRecord
		var lat sql.NullFloat64
		if err := rows.Scan(&c.TS, &c.OK, &lat, &c.Msg); err != nil {
			return nil, err
		}
		if lat.Valid {
			v := lat.Float64
			c.LatencyMS = &v
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DayBar is one day of a 90-day uptime bar.
type DayBar struct {
	Day   string   `json:"day"`
	Up    int64    `json:"up"`
	Down  int64    `json:"down"`
	Maint int64    `json:"maint"`
	Pct   *float64 `json:"pct"`
}

// DailyBars returns the last `days` days (oldest first) for each monitor,
// with empty days filled in.
func (s *Store) DailyBars(ctx context.Context, ids []int64, days int, at time.Time) (map[int64][]DayBar, error) {
	out := map[int64][]DayBar{}
	if len(ids) == 0 {
		return out, nil
	}
	first := at.UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	q, args := inClause(`SELECT monitor_id, day, up, down, maint FROM monitor_daily WHERE day >= ? AND monitor_id IN `, ids, first)
	rows, err := s.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[int64]map[string]DayBar{}
	for rows.Next() {
		var id int64
		var b DayBar
		if err := rows.Scan(&id, &b.Day, &b.Up, &b.Down, &b.Maint); err != nil {
			return nil, err
		}
		if found[id] == nil {
			found[id] = map[string]DayBar{}
		}
		b.Pct = pctOf(b.Up, b.Down)
		found[id][b.Day] = b
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		bars := make([]DayBar, days)
		for i := range days {
			d := at.UTC().AddDate(0, 0, -(days - 1 - i)).Format("2006-01-02")
			if b, ok := found[id][d]; ok {
				bars[i] = b
			} else {
				bars[i] = DayBar{Day: d}
			}
		}
		out[id] = bars
	}
	return out, nil
}

// PruneMonitors drops raw checks after 7 days, hourly counters after 90 and
// daily counters after 400.
func (s *Store) PruneMonitors(ctx context.Context, at time.Time) error {
	if _, err := s.W.ExecContext(ctx, `DELETE FROM monitor_checks WHERE ts < ?`, at.Add(-7*24*time.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.W.ExecContext(ctx, `DELETE FROM monitor_hourly WHERE ts < ?`, at.Add(-90*24*time.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.W.ExecContext(ctx, `DELETE FROM monitor_daily WHERE day < ?`, at.UTC().AddDate(0, 0, -400).Format("2006-01-02")); err != nil {
		return err
	}
	_, err := s.W.ExecContext(ctx, `DELETE FROM notification_log WHERE ts < ?`, at.Add(-90*24*time.Hour).UnixMilli())
	return err
}

func inClause(prefix string, ids []int64, lead ...any) (string, []any) {
	q := prefix + "("
	args := append([]any{}, lead...)
	for i, id := range ids {
		if i > 0 {
			q += ","
		}
		q += "?"
		args = append(args, id)
	}
	return q + ")", args
}

func nullFloat(f *float64) sql.NullFloat64 {
	if f == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *f, Valid: true}
}

func nonNilIDs(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func joinList(list []string) string {
	out := make([]string, 0, len(list))
	for _, t := range list {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, ",")
}

// IsNotFound reports whether err means the row does not exist.
func IsNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// BackfillMonitor writes a batch of historical checks in one transaction:
// raw rows for checks at or after rawSince, hourly and daily aggregates for
// all of them, then the monitor's state. Used by demo mode.
func (s *Store) BackfillMonitor(ctx context.Context, id int64, checks []CheckRecord, rawSince int64, st MonitorState) error {
	type agg struct {
		up, down, maint int64
		latSum          float64
		latN            int64
		latMax          float64
	}
	hours := map[int64]*agg{}
	days := map[string]*agg{}
	add := func(a *agg, c CheckRecord) {
		switch {
		case c.Maint:
			a.maint++
		case c.OK:
			a.up++
		default:
			a.down++
		}
		if c.OK && c.LatencyMS != nil {
			a.latSum += *c.LatencyMS
			a.latN++
			a.latMax = max(a.latMax, *c.LatencyMS)
		}
	}
	for _, c := range checks {
		t := time.UnixMilli(c.TS).UTC()
		h := t.Truncate(time.Hour).UnixMilli()
		d := t.Format("2006-01-02")
		if hours[h] == nil {
			hours[h] = &agg{}
		}
		if days[d] == nil {
			days[d] = &agg{}
		}
		add(hours[h], c)
		add(days[d], c)
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		for _, c := range checks {
			if c.TS < rawSince {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO monitor_checks (monitor_id, ts, ok, latency_ms, msg) VALUES (?, ?, ?, ?, ?)`,
				id, c.TS, c.OK, nullFloat(c.LatencyMS), truncateStr(c.Msg, 500)); err != nil {
				return err
			}
		}
		for h, a := range hours {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO monitor_hourly (monitor_id, ts, up, down, maint, latency_sum, latency_n, latency_max)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, h, a.up, a.down, a.maint, a.latSum, a.latN, a.latMax); err != nil {
				return err
			}
		}
		for d, a := range days {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO monitor_daily (monitor_id, day, up, down, maint, latency_sum, latency_n)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, id, d, a.up, a.down, a.maint, a.latSum, a.latN); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE monitors SET status = ?, fail_count = ?, notified = ?, last_check_at = ?, last_change_at = ?,
			last_latency_ms = ?, last_msg = ?, cert_expires_at = ? WHERE id = ?`,
			st.Status, st.FailCount, st.Notified, st.LastCheckAt, st.LastChangeAt, nullFloat(st.LastLatencyMS), truncateStr(st.LastMsg, 500), st.CertExpiresAt, id)
		return err
	})
}

// ChecksWindow returns a monitor's checks in [from, to], oldest first.
func (s *Store) ChecksWindow(ctx context.Context, id int64, from, to int64) ([]CheckRecord, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT ts, ok, latency_ms, msg FROM monitor_checks WHERE monitor_id = ? AND ts BETWEEN ? AND ? ORDER BY ts LIMIT 5000`, id, from, to)
	if err != nil {
		return nil, fmt.Errorf("checks window: %w", err)
	}
	defer rows.Close()
	out := []CheckRecord{}
	for rows.Next() {
		var c CheckRecord
		var lat sql.NullFloat64
		if err := rows.Scan(&c.TS, &c.OK, &lat, &c.Msg); err != nil {
			return nil, err
		}
		if lat.Valid {
			v := lat.Float64
			c.LatencyMS = &v
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
