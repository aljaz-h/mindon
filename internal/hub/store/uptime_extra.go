package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// Channel is a notification channel. Config is encrypted at rest; the store
// only sees the ciphertext.
type Channel struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	ConfigEnc string `json:"-"`
	Enabled   bool   `json:"enabled"`
	IsDefault bool   `json:"isDefault"`
	CreatedAt int64  `json:"createdAt"`
}

// Channels lists notification channels.
func (s *Store) Channels(ctx context.Context) ([]Channel, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, name, type, config_enc, enabled, is_default, created_at FROM notification_channels ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Channel{}
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.Name, &c.Type, &c.ConfigEnc, &c.Enabled, &c.IsDefault, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Channel returns one channel.
func (s *Store) Channel(ctx context.Context, id int64) (Channel, error) {
	var c Channel
	err := s.R.QueryRowContext(ctx, `SELECT id, name, type, config_enc, enabled, is_default, created_at FROM notification_channels WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Type, &c.ConfigEnc, &c.Enabled, &c.IsDefault, &c.CreatedAt)
	return c, err
}

// SaveChannel creates or updates a channel.
func (s *Store) SaveChannel(ctx context.Context, c Channel) (Channel, error) {
	if c.ID == 0 {
		res, err := s.W.ExecContext(ctx, `INSERT INTO notification_channels (name, type, config_enc, enabled, is_default, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			c.Name, c.Type, c.ConfigEnc, c.Enabled, c.IsDefault, now())
		if err != nil {
			return c, fmt.Errorf("save channel: %w", err)
		}
		c.ID, _ = res.LastInsertId()
	} else {
		res, err := s.W.ExecContext(ctx, `UPDATE notification_channels SET name = ?, type = ?, config_enc = ?, enabled = ?, is_default = ? WHERE id = ?`,
			c.Name, c.Type, c.ConfigEnc, c.Enabled, c.IsDefault, c.ID)
		if err != nil {
			return c, fmt.Errorf("save channel: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return c, sql.ErrNoRows
		}
	}
	return s.Channel(ctx, c.ID)
}

// DeleteChannel removes a channel.
func (s *Store) DeleteChannel(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM notification_channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// Notification is a sent (or failed) notification.
type Notification struct {
	ID         int64  `json:"id"`
	TS         int64  `json:"ts"`
	ChannelID  int64  `json:"channelId"`
	Channel    string `json:"channel"`
	MonitorID  int64  `json:"monitorId"`
	IncidentID int64  `json:"incidentId,omitempty"`
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
}

// AddNotification records a delivery attempt.
func (s *Store) AddNotification(ctx context.Context, n Notification) error {
	if n.TS == 0 {
		n.TS = now()
	}
	_, err := s.W.ExecContext(ctx, `INSERT INTO notification_log (ts, channel_id, channel, monitor_id, incident_id, kind, title, ok, error) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.TS, nullInt(n.ChannelID), n.Channel, nullInt(n.MonitorID), nullInt(n.IncidentID), n.Kind, n.Title, n.OK, truncateStr(n.Error, 500))
	return err
}

// Notifications returns the newest notifications, optionally for a monitor.
func (s *Store) Notifications(ctx context.Context, monitorID int64, limit int) ([]Notification, error) {
	if monitorID > 0 {
		return s.notifications(ctx, `WHERE monitor_id = ?`, monitorID, limit)
	}
	return s.notifications(ctx, ``, nil, limit)
}

// IncidentNotifications returns what was sent about an incident, oldest first.
func (s *Store) IncidentNotifications(ctx context.Context, incidentID int64) ([]Notification, error) {
	out, err := s.notifications(ctx, `WHERE incident_id = ?`, incidentID, 200)
	slices.Reverse(out)
	return out, err
}

func (s *Store) notifications(ctx context.Context, where string, arg any, limit int) ([]Notification, error) {
	q := `SELECT id, ts, COALESCE(channel_id, 0), channel, COALESCE(monitor_id, 0), COALESCE(incident_id, 0), kind, title, ok, error FROM notification_log ` +
		where + ` ORDER BY id DESC LIMIT ?`
	args := []any{limit}
	if arg != nil {
		args = []any{arg, limit}
	}
	rows, err := s.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.TS, &n.ChannelID, &n.Channel, &n.MonitorID, &n.IncidentID, &n.Kind, &n.Title, &n.OK, &n.Error); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Maintenance is a window during which monitors don't alert.
type Maintenance struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	StartsAt   int64   `json:"startsAt"`
	EndsAt     int64   `json:"endsAt"`
	Recurrence string  `json:"recurrence"`
	Monitors   []int64 `json:"monitors"`
	CreatedAt  int64   `json:"createdAt"`
}

// ActiveAt reports whether the window covers t, taking recurrence into
// account.
func (m Maintenance) ActiveAt(t time.Time) bool {
	ms := t.UnixMilli()
	if ms < m.StartsAt {
		return false
	}
	dur := m.EndsAt - m.StartsAt
	var period int64
	switch m.Recurrence {
	case "daily":
		period = 24 * time.Hour.Milliseconds()
	case "weekly":
		period = 7 * 24 * time.Hour.Milliseconds()
	default:
		return ms < m.EndsAt
	}
	return (ms-m.StartsAt)%period < dur
}

// Covers reports whether the window applies to a monitor.
func (m Maintenance) Covers(monitorID int64) bool {
	if len(m.Monitors) == 0 {
		return true
	}
	for _, id := range m.Monitors {
		if id == monitorID {
			return true
		}
	}
	return false
}

// Maintenances lists maintenance windows.
func (s *Store) Maintenances(ctx context.Context) ([]Maintenance, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, name, starts_at, ends_at, recurrence, monitors_json, created_at FROM maintenance_windows ORDER BY starts_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Maintenance{}
	for rows.Next() {
		var m Maintenance
		var mons string
		if err := rows.Scan(&m.ID, &m.Name, &m.StartsAt, &m.EndsAt, &m.Recurrence, &mons, &m.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(mons), &m.Monitors)
		m.Monitors = nonNilIDs(m.Monitors)
		out = append(out, m)
	}
	return out, rows.Err()
}

// SaveMaintenance creates or updates a window.
func (s *Store) SaveMaintenance(ctx context.Context, m Maintenance) (Maintenance, error) {
	mons, _ := json.Marshal(nonNilIDs(m.Monitors))
	if m.ID == 0 {
		m.CreatedAt = now()
		res, err := s.W.ExecContext(ctx, `INSERT INTO maintenance_windows (name, starts_at, ends_at, recurrence, monitors_json, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			m.Name, m.StartsAt, m.EndsAt, m.Recurrence, string(mons), m.CreatedAt)
		if err != nil {
			return m, err
		}
		m.ID, _ = res.LastInsertId()
		return m, nil
	}
	res, err := s.W.ExecContext(ctx, `UPDATE maintenance_windows SET name = ?, starts_at = ?, ends_at = ?, recurrence = ?, monitors_json = ? WHERE id = ?`,
		m.Name, m.StartsAt, m.EndsAt, m.Recurrence, string(mons), m.ID)
	if err != nil {
		return m, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return m, sql.ErrNoRows
	}
	return m, nil
}

// DeleteMaintenance removes a window.
func (s *Store) DeleteMaintenance(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM maintenance_windows WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// StatusGroup is a titled list of monitors on a status page.
type StatusGroup struct {
	Name     string  `json:"name"`
	Monitors []int64 `json:"monitors"`
}

// StatusPage is a public page showing selected monitors.
type StatusPage struct {
	ID           int64         `json:"id"`
	Slug         string        `json:"slug"`
	Title        string        `json:"title"`
	Description  string        `json:"description"`
	Theme        string        `json:"theme"`
	CustomDomain string        `json:"customDomain"`
	Published    bool          `json:"published"`
	Groups       []StatusGroup `json:"groups"`
	CreatedAt    int64         `json:"createdAt"`
}

const pageCols = `id, slug, title, description, theme, COALESCE(custom_domain, ''), published, groups_json, created_at`

func scanPage(row interface{ Scan(...any) error }) (StatusPage, error) {
	var p StatusPage
	var groups string
	if err := row.Scan(&p.ID, &p.Slug, &p.Title, &p.Description, &p.Theme, &p.CustomDomain, &p.Published, &groups, &p.CreatedAt); err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(groups), &p.Groups)
	if p.Groups == nil {
		p.Groups = []StatusGroup{}
	}
	for i := range p.Groups {
		p.Groups[i].Monitors = nonNilIDs(p.Groups[i].Monitors)
	}
	return p, nil
}

// StatusPages lists all status pages.
func (s *Store) StatusPages(ctx context.Context) ([]StatusPage, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+pageCols+` FROM status_pages ORDER BY title COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusPage{}
	for rows.Next() {
		p, err := scanPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// StatusPage returns a page by id.
func (s *Store) StatusPage(ctx context.Context, id int64) (StatusPage, error) {
	return scanPage(s.R.QueryRowContext(ctx, `SELECT `+pageCols+` FROM status_pages WHERE id = ?`, id))
}

// StatusPageBySlug returns a page by its slug.
func (s *Store) StatusPageBySlug(ctx context.Context, slug string) (StatusPage, error) {
	return scanPage(s.R.QueryRowContext(ctx, `SELECT `+pageCols+` FROM status_pages WHERE slug = ?`, slug))
}

// StatusPageByDomain returns a published page served on a custom domain.
func (s *Store) StatusPageByDomain(ctx context.Context, host string) (StatusPage, error) {
	return scanPage(s.R.QueryRowContext(ctx, `SELECT `+pageCols+` FROM status_pages WHERE custom_domain = ? COLLATE NOCASE AND published = 1`, host))
}

// SaveStatusPage creates or updates a page.
func (s *Store) SaveStatusPage(ctx context.Context, p StatusPage) (StatusPage, error) {
	groups, _ := json.Marshal(p.Groups)
	if p.Groups == nil {
		groups = []byte("[]")
	}
	if p.ID == 0 {
		res, err := s.W.ExecContext(ctx, `INSERT INTO status_pages (slug, title, description, theme, custom_domain, published, groups_json, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, p.Slug, p.Title, p.Description, p.Theme, nullStr(p.CustomDomain), p.Published, string(groups), now())
		if err != nil {
			return p, fmt.Errorf("save status page: %w", err)
		}
		p.ID, _ = res.LastInsertId()
	} else {
		res, err := s.W.ExecContext(ctx, `UPDATE status_pages SET slug = ?, title = ?, description = ?, theme = ?, custom_domain = ?, published = ?, groups_json = ? WHERE id = ?`,
			p.Slug, p.Title, p.Description, p.Theme, nullStr(p.CustomDomain), p.Published, string(groups), p.ID)
		if err != nil {
			return p, fmt.Errorf("save status page: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return p, sql.ErrNoRows
		}
	}
	return s.StatusPage(ctx, p.ID)
}

// DeleteStatusPage removes a page and its incident posts.
func (s *Store) DeleteStatusPage(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM status_pages WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// StatusIncident is a post on a status page.
type StatusIncident struct {
	ID         int64  `json:"id"`
	PageID     int64  `json:"pageId"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Status     string `json:"status"`
	CreatedAt  int64  `json:"createdAt"`
	UpdatedAt  int64  `json:"updatedAt"`
	ResolvedAt int64  `json:"resolvedAt"`
}

// StatusIncidents returns a page's posts, newest first, created after since.
func (s *Store) StatusIncidents(ctx context.Context, pageID, since int64) ([]StatusIncident, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, page_id, title, body, status, created_at, updated_at, resolved_at FROM status_incidents
		WHERE page_id = ? AND (created_at >= ? OR resolved_at = 0) ORDER BY created_at DESC LIMIT 50`, pageID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusIncident{}
	for rows.Next() {
		var i StatusIncident
		if err := rows.Scan(&i.ID, &i.PageID, &i.Title, &i.Body, &i.Status, &i.CreatedAt, &i.UpdatedAt, &i.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// SaveStatusIncident creates or updates a post. Resolving sets resolved_at.
func (s *Store) SaveStatusIncident(ctx context.Context, i StatusIncident) (StatusIncident, error) {
	t := now()
	i.UpdatedAt = t
	resolved := int64(0)
	if i.Status == "resolved" {
		resolved = t
	}
	if i.ID == 0 {
		i.CreatedAt = t
		i.ResolvedAt = resolved
		res, err := s.W.ExecContext(ctx, `INSERT INTO status_incidents (page_id, title, body, status, created_at, updated_at, resolved_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			i.PageID, i.Title, i.Body, i.Status, i.CreatedAt, i.UpdatedAt, i.ResolvedAt)
		if err != nil {
			return i, err
		}
		i.ID, _ = res.LastInsertId()
		return i, nil
	}
	res, err := s.W.ExecContext(ctx, `UPDATE status_incidents SET title = ?, body = ?, status = ?, updated_at = ?,
		resolved_at = CASE WHEN ? = 0 THEN 0 WHEN resolved_at > 0 THEN resolved_at ELSE ? END WHERE id = ? AND page_id = ?`,
		i.Title, i.Body, i.Status, i.UpdatedAt, resolved, resolved, i.ID, i.PageID)
	if err != nil {
		return i, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return i, sql.ErrNoRows
	}
	return i, nil
}

// DeleteStatusIncident removes a post.
func (s *Store) DeleteStatusIncident(ctx context.Context, pageID, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM status_incidents WHERE id = ? AND page_id = ?`, id, pageID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
