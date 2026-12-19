package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/aljaz-h/mindon/internal/protocol"
)

// System is a monitored machine.
type System struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Tags         string `json:"tags"`
	IsLocal      bool   `json:"isLocal"`
	Hostname     string `json:"hostname"`
	OS           string `json:"os"`
	Kernel       string `json:"kernel"`
	Arch         string `json:"arch"`
	CPUModel     string `json:"cpuModel"`
	Cores        int    `json:"cores"`
	RAMBytes     int64  `json:"ramBytes"`
	IP           string `json:"ip"`
	AgentVersion string `json:"agentVersion"`
	HasDocker    bool   `json:"hasDocker"`
	BootTime     int64  `json:"bootTime"`
	Status       string `json:"status"`
	LastSeenAt   int64  `json:"lastSeenAt"`
	CreatedAt    int64  `json:"createdAt"`

	ActionsEnabled bool     `json:"actionsEnabled"`
	LogStorage     bool     `json:"logStorage"`
	AgentFeatures  []string `json:"agentFeatures"`
	DockerVersion  string   `json:"dockerVersion"`
	// Paused servers stay connected; their samples are dropped and rules
	// skip them.
	Paused bool `json:"paused"`
}

// HasFeature reports whether the system's agent advertised a feature.
func (x System) HasFeature(f string) bool {
	for _, v := range x.AgentFeatures {
		if v == f {
			return true
		}
	}
	return false
}

const systemCols = `id, name, tags, is_local, hostname, os, kernel, arch, cpu_model, cores, ram_bytes, ip, agent_version, has_docker, boot_time, status, last_seen_at, created_at, actions_enabled, log_storage, agent_features, docker_version, paused`

func scanSystem(row interface{ Scan(...any) error }) (System, error) {
	var x System
	var features string
	err := row.Scan(&x.ID, &x.Name, &x.Tags, &x.IsLocal, &x.Hostname, &x.OS, &x.Kernel, &x.Arch, &x.CPUModel, &x.Cores,
		&x.RAMBytes, &x.IP, &x.AgentVersion, &x.HasDocker, &x.BootTime, &x.Status, &x.LastSeenAt, &x.CreatedAt,
		&x.ActionsEnabled, &x.LogStorage, &features, &x.DockerVersion, &x.Paused)
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	x.AgentFeatures = splitList(features)
	return x, err
}

// Systems lists all systems, local first then by name.
func (s *Store) Systems(ctx context.Context) ([]System, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT `+systemCols+` FROM systems ORDER BY is_local DESC, name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []System
	for rows.Next() {
		x, err := scanSystem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// System returns one system.
func (s *Store) System(ctx context.Context, id string) (System, error) {
	return scanSystem(s.R.QueryRowContext(ctx, `SELECT `+systemCols+` FROM systems WHERE id = ?`, id))
}

// CreateSystem inserts a system.
func (s *Store) CreateSystem(ctx context.Context, x System) error {
	if x.CreatedAt == 0 {
		x.CreatedAt = now()
	}
	_, err := s.W.ExecContext(ctx, `INSERT INTO systems (id, name, tags, is_local, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		x.ID, x.Name, x.Tags, x.IsLocal, x.Status, x.CreatedAt)
	if err != nil {
		return fmt.Errorf("create system: %w", err)
	}
	return nil
}

// EnsureLocalSystem creates the hub's own system on first start.
func (s *Store) EnsureLocalSystem(ctx context.Context, id, name string) error {
	_, err := s.W.ExecContext(ctx, `INSERT INTO systems (id, name, is_local, status, created_at) VALUES (?, ?, 1, 'online', ?) ON CONFLICT(id) DO NOTHING`, id, name, now())
	return err
}

// UpdateSystemInfo stores what the agent reported in its hello and marks the
// system online.
func (s *Store) UpdateSystemInfo(ctx context.Context, id string, h protocol.Hello) error {
	_, err := s.W.ExecContext(ctx, `UPDATE systems SET hostname = ?, os = ?, kernel = ?, arch = ?, cpu_model = ?, cores = ?, ram_bytes = ?, ip = ?,
		agent_version = ?, has_docker = ?, boot_time = ?, agent_features = ?, docker_version = ?, status = 'online', last_seen_at = ? WHERE id = ?`,
		h.Hostname, h.OS, h.Kernel, h.Arch, h.CPUModel, h.Cores, int64(h.RAMBytes), h.IP, h.AgentVersion, h.HasDocker, h.BootTime,
		strings.Join(h.Features, ","), h.DockerVersion, now(), id)
	return err
}

// SetSystemStatus updates the connection status.
func (s *Store) SetSystemStatus(ctx context.Context, id, status string) error {
	_, err := s.W.ExecContext(ctx, `UPDATE systems SET status = ?, last_seen_at = ? WHERE id = ?`, status, now(), id)
	return err
}

// SystemSettings are the per-server switches.
type SystemSettings struct {
	ActionsEnabled *bool
	LogStorage     *bool
	Paused         *bool
}

// UpdateSystemSettings changes the switches that are set.
func (s *Store) UpdateSystemSettings(ctx context.Context, id string, in SystemSettings) error {
	if in.ActionsEnabled != nil {
		if _, err := s.W.ExecContext(ctx, `UPDATE systems SET actions_enabled = ? WHERE id = ?`, *in.ActionsEnabled, id); err != nil {
			return err
		}
	}
	if in.LogStorage != nil {
		if _, err := s.W.ExecContext(ctx, `UPDATE systems SET log_storage = ? WHERE id = ?`, *in.LogStorage, id); err != nil {
			return err
		}
	}
	if in.Paused != nil {
		if _, err := s.W.ExecContext(ctx, `UPDATE systems SET paused = ? WHERE id = ?`, *in.Paused, id); err != nil {
			return err
		}
	}
	return nil
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// RenameSystem changes a system's name and tags.
func (s *Store) RenameSystem(ctx context.Context, id, name, tags string) error {
	res, err := s.W.ExecContext(ctx, `UPDATE systems SET name = ?, tags = ? WHERE id = ?`, name, tags, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSystem removes a system with its containers and metrics. Deleting
// also revokes its agent key.
func (s *Store) DeleteSystem(ctx context.Context, id string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM metrics_container_raw WHERE container_id IN (SELECT id FROM containers WHERE system_id = ?)`,
			`DELETE FROM metrics_container_1m WHERE container_id IN (SELECT id FROM containers WHERE system_id = ?)`,
			`DELETE FROM metrics_container_1h WHERE container_id IN (SELECT id FROM containers WHERE system_id = ?)`,
			`DELETE FROM metrics_host_raw WHERE system_id = ?`,
			`DELETE FROM metrics_host_1m WHERE system_id = ?`,
			`DELETE FROM metrics_host_1h WHERE system_id = ?`,
			`DELETE FROM events WHERE system_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM systems WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// CreateEnrollment stores a single-use enrollment token for a pending system.
func (s *Store) CreateEnrollment(ctx context.Context, sys System, tokenHash string, userID int64, expiresAt int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		t := now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO systems (id, name, tags, status, created_at) VALUES (?, ?, ?, 'pending', ?)`, sys.ID, sys.Name, sys.Tags, t); err != nil {
			return fmt.Errorf("create system: %w", err)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO enrollment_tokens (token_hash, system_id, created_by, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
			tokenHash, sys.ID, nullInt(userID), expiresAt, t)
		return err
	})
}

// ErrTokenInvalid is returned for unknown, used or expired tokens and keys.
var ErrTokenInvalid = errors.New("invalid or expired token")

// RedeemEnrollment marks an enrollment token used and stores the new agent
// key hash on its system, atomically.
func (s *Store) RedeemEnrollment(ctx context.Context, tokenHash, keyHash string) (string, error) {
	var systemID string
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT system_id FROM enrollment_tokens WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`, tokenHash, now()).Scan(&systemID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTokenInvalid
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE enrollment_tokens SET used_at = ? WHERE token_hash = ?`, now(), tokenHash); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE systems SET agent_key_hash = ? WHERE id = ?`, keyHash, systemID)
		return err
	})
	return systemID, err
}

// SystemByKey finds the system an agent key belongs to.
func (s *Store) SystemByKey(ctx context.Context, keyHash string) (string, error) {
	var id string
	err := s.R.QueryRowContext(ctx, `SELECT id FROM systems WHERE agent_key_hash = ?`, keyHash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrTokenInvalid
	}
	return id, err
}

// RotateAgentKey replaces a system's agent key, disconnecting old agents.
func (s *Store) RotateAgentKey(ctx context.Context, id, keyHash string) error {
	_, err := s.W.ExecContext(ctx, `UPDATE systems SET agent_key_hash = ? WHERE id = ?`, keyHash, id)
	return err
}

// MarkAllRemoteOffline is used at startup: no agent is connected yet.
func (s *Store) MarkAllRemoteOffline(ctx context.Context) error {
	_, err := s.W.ExecContext(ctx, `UPDATE systems SET status = 'offline' WHERE status = 'online' AND is_local = 0`)
	return err
}
