package store

import (
	"context"
	"database/sql"
	"errors"
)

// StartGroup is a heading on the start page.
type StartGroup struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
}

// StartTile is one service on the start page. SystemID, ContainerName and
// MonitorID link it to what Mindon already watches, for live status.
type StartTile struct {
	ID            int64  `json:"id"`
	GroupID       int64  `json:"groupId"` // 0 = not in a group
	Name          string `json:"name"`
	URL           string `json:"url"`
	Description   string `json:"description"`
	Icon          string `json:"icon"` // "", "si:<slug>" or "img:<sha256>"
	Position      int    `json:"position"`
	SystemID      string `json:"systemId"`
	ContainerName string `json:"containerName"`
	MonitorID     int64  `json:"monitorId"`
	Public        bool   `json:"public"`
	CreatedAt     int64  `json:"createdAt"`
}

// StartGroups lists groups in order.
func (s *Store) StartGroups(ctx context.Context) ([]StartGroup, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, name, position FROM start_groups ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StartGroup{}
	for rows.Next() {
		var g StartGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.Position); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SaveStartGroup creates (ID 0, placed last) or renames a group.
func (s *Store) SaveStartGroup(ctx context.Context, g StartGroup) (StartGroup, error) {
	if g.ID == 0 {
		err := s.W.QueryRowContext(ctx, `INSERT INTO start_groups (name, position) VALUES (?, (SELECT coalesce(max(position), -1) + 1 FROM start_groups)) RETURNING id, position`,
			g.Name).Scan(&g.ID, &g.Position)
		return g, err
	}
	err := s.W.QueryRowContext(ctx, `UPDATE start_groups SET name = ? WHERE id = ? RETURNING position`, g.Name, g.ID).Scan(&g.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	return g, err
}

// DeleteStartGroup removes a group; its tiles move out of any group.
func (s *Store) DeleteStartGroup(ctx context.Context, id int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE start_tiles SET group_id = NULL WHERE group_id = ?`, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM start_groups WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

const tileCols = `id, coalesce(group_id, 0), name, url, description, icon, position, coalesce(system_id, ''), container_name, coalesce(monitor_id, 0), public, created_at`

func scanTile(row interface{ Scan(...any) error }) (StartTile, error) {
	var t StartTile
	err := row.Scan(&t.ID, &t.GroupID, &t.Name, &t.URL, &t.Description, &t.Icon, &t.Position, &t.SystemID, &t.ContainerName, &t.MonitorID, &t.Public, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// StartTiles lists tiles in order.
func (s *Store) StartTiles(ctx context.Context) ([]StartTile, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+tileCols+` FROM start_tiles ORDER BY coalesce(group_id, 0), position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StartTile{}
	for rows.Next() {
		t, err := scanTile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// StartTile returns one tile.
func (s *Store) StartTile(ctx context.Context, id int64) (StartTile, error) {
	return scanTile(s.R.QueryRowContext(ctx, `SELECT `+tileCols+` FROM start_tiles WHERE id = ?`, id))
}

// SaveStartTile creates (ID 0, placed last in its group) or updates a tile.
// Updating keeps the tile's place unless it moves to another group.
func (s *Store) SaveStartTile(ctx context.Context, t StartTile) (StartTile, error) {
	args := []any{nullInt(t.GroupID), t.Name, t.URL, t.Description, t.Icon, nullStr(t.SystemID), t.ContainerName, nullInt(t.MonitorID), t.Public}
	if t.ID == 0 {
		var id int64
		err := s.W.QueryRowContext(ctx, `INSERT INTO start_tiles (group_id, name, url, description, icon, system_id, container_name, monitor_id, public, created_at, position)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT coalesce(max(position), -1) + 1 FROM start_tiles WHERE coalesce(group_id, 0) = ?)) RETURNING id`,
			append(args, now(), t.GroupID)...).Scan(&id)
		if err != nil {
			return t, err
		}
		return s.StartTile(ctx, id)
	}
	old, err := s.StartTile(ctx, t.ID)
	if err != nil {
		return t, err
	}
	pos := old.Position
	if old.GroupID != t.GroupID {
		if err := s.R.QueryRowContext(ctx, `SELECT coalesce(max(position), -1) + 1 FROM start_tiles WHERE coalesce(group_id, 0) = ?`, t.GroupID).Scan(&pos); err != nil {
			return t, err
		}
	}
	_, err = s.W.ExecContext(ctx, `UPDATE start_tiles SET group_id = ?, name = ?, url = ?, description = ?, icon = ?, system_id = ?, container_name = ?, monitor_id = ?, public = ?, position = ?
		WHERE id = ?`, append(args, pos, t.ID)...)
	if err != nil {
		return t, err
	}
	return s.StartTile(ctx, t.ID)
}

// DeleteStartTile removes a tile.
func (s *Store) DeleteStartTile(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM start_tiles WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// TilePlace is a tile's group and position after a drag.
type TilePlace struct {
	ID       int64 `json:"id"`
	GroupID  int64 `json:"groupId"`
	Position int   `json:"position"`
}

// SaveStartLayout stores a new order of groups and tiles in one go. Unknown
// ids are ignored; a tile in an unknown group goes to no group.
func (s *Store) SaveStartLayout(ctx context.Context, groups []int64, tiles []TilePlace) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		known := map[int64]bool{}
		for i, id := range groups {
			res, err := tx.ExecContext(ctx, `UPDATE start_groups SET position = ? WHERE id = ?`, i, id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				known[id] = true
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM start_groups`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			known[id] = true
		}
		rows.Close()
		for _, t := range tiles {
			g := t.GroupID
			if !known[g] {
				g = 0
			}
			if _, err := tx.ExecContext(ctx, `UPDATE start_tiles SET group_id = ?, position = ? WHERE id = ?`, nullInt(g), t.Position, t.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// StartIcon is an uploaded or fetched picture.
type StartIcon struct {
	ID   string
	Mime string
	Data []byte
}

// SaveStartIcon stores an icon under its content hash (idempotent).
func (s *Store) SaveStartIcon(ctx context.Context, ic StartIcon) error {
	_, err := s.W.ExecContext(ctx, `INSERT INTO start_icons (id, mime, data, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		ic.ID, ic.Mime, ic.Data, now())
	return err
}

// StartIcon returns an icon.
func (s *Store) StartIcon(ctx context.Context, id string) (StartIcon, error) {
	ic := StartIcon{ID: id}
	err := s.R.QueryRowContext(ctx, `SELECT mime, data FROM start_icons WHERE id = ?`, id).Scan(&ic.Mime, &ic.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return ic, ErrNotFound
	}
	return ic, err
}

// PruneStartIcons deletes icons no tile uses and returns how many.
func (s *Store) PruneStartIcons(ctx context.Context) (int64, error) {
	res, err := s.W.ExecContext(ctx, `DELETE FROM start_icons WHERE created_at < ? AND id NOT IN (SELECT substr(icon, 5) FROM start_tiles WHERE icon LIKE 'img:%')`,
		now()-24*3600*1000)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
