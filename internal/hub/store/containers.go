package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aljaz-h/mindon/internal/protocol"
)

// Container is a container seen on a system.
type Container struct {
	ID           int64             `json:"id"`
	SystemID     string            `json:"systemId"`
	DockerID     string            `json:"dockerId"`
	Name         string            `json:"name"`
	Image        string            `json:"image"`
	State        string            `json:"state"`
	Status       string            `json:"status"`
	Health       string            `json:"health"`
	RestartCount int               `json:"restartCount"`
	Created      int64             `json:"created"`
	StartedAt    int64             `json:"startedAt"`
	Labels       map[string]string `json:"labels"`
	Ports        []string          `json:"ports"`
	LastSeenAt   int64             `json:"lastSeenAt"`
	// LogStorage is "inherit" (follow the server), "on" or "off".
	LogStorage string `json:"logStorage"`
	// Image details from agents 0.6+: the reference the container was
	// created with, the local image ID, its registry digests and version.
	ImageRef       string   `json:"imageRef"`
	ImageID        string   `json:"imageId"`
	RepoDigests    []string `json:"repoDigests"`
	ImageVersion   string   `json:"imageVersion"`
	UpdateNotified string   `json:"-"`
}

// StateRemoved marks containers that no longer exist on their host. Their
// history is kept until retention removes it.
const StateRemoved = "removed"

// SaveContainerMetrics upserts the containers of one system, writes their raw
// metrics and marks containers missing from the sample as removed. It returns
// the container ids keyed by name.
func (s *Store) SaveContainerMetrics(ctx context.Context, systemID string, ts int64, cm protocol.ContainerMetrics) (map[string]int64, error) {
	ids := make(map[string]int64, len(cm.Containers))
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		// Image columns keep their old values when a sample lacks them (an
		// older agent, or an inspect that failed this time).
		up, err := tx.PrepareContext(ctx, `INSERT INTO containers (system_id, docker_id, name, image, state, status, health, restart_count, created, started_at, labels_json, ports_json, last_seen_at, created_at,
			  image_ref, image_id, repo_digests_json, image_version)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(system_id, name) DO UPDATE SET docker_id = excluded.docker_id, image = excluded.image, state = excluded.state,
			  status = excluded.status, health = excluded.health, restart_count = excluded.restart_count, created = excluded.created,
			  started_at = excluded.started_at, labels_json = excluded.labels_json, ports_json = excluded.ports_json, last_seen_at = excluded.last_seen_at,
			  image_ref = CASE WHEN excluded.image_ref != '' THEN excluded.image_ref ELSE containers.image_ref END,
			  image_id = CASE WHEN excluded.image_id != '' THEN excluded.image_id ELSE containers.image_id END,
			  repo_digests_json = CASE WHEN excluded.image_id != '' THEN excluded.repo_digests_json ELSE containers.repo_digests_json END,
			  image_version = CASE WHEN excluded.image_id != '' THEN excluded.image_version ELSE containers.image_version END
			RETURNING id`)
		if err != nil {
			return err
		}
		defer up.Close()
		ins, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO metrics_container_raw (container_id, ts, cpu, mem, mem_limit, net_rx, net_tx, blk_r, blk_w) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer ins.Close()
		inst, err := tx.PrepareContext(ctx, `INSERT INTO container_instances (container_id, docker_id, image, state, created, first_seen, last_seen)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(container_id, docker_id) DO NOTHING`)
		if err != nil {
			return err
		}
		defer inst.Close()
		for _, c := range cm.Containers {
			labels, _ := json.Marshal(nonNilMap(c.Labels))
			ports, _ := json.Marshal(nonNilSlice(c.Ports))
			digests, _ := json.Marshal(nonNilSlice(c.RepoDigests))
			var id int64
			if err := up.QueryRowContext(ctx, systemID, c.DockerID, c.Name, c.Image, c.State, c.Status, c.Health, c.RestartCount,
				c.Created, c.StartedAt, string(labels), string(ports), ts, ts, c.ImageRef, c.ImageID, string(digests), c.ImageVersion).Scan(&id); err != nil {
				return fmt.Errorf("upsert container %s: %w", c.Name, err)
			}
			ids[c.Name] = id
			// A new Docker id under this name: the earlier ones are gone.
			if r, err := inst.ExecContext(ctx, id, c.DockerID, c.Image, c.State, c.Created, ts, ts); err != nil {
				return fmt.Errorf("container instance %s: %w", c.Name, err)
			} else if n, _ := r.RowsAffected(); n == 1 {
				if _, err := tx.ExecContext(ctx, `UPDATE container_instances SET state = ?, last_seen = ? WHERE container_id = ? AND docker_id != ? AND state != ?`,
					StateRemoved, ts, id, c.DockerID, StateRemoved); err != nil {
					return err
				}
			}
			if c.State == "running" {
				if _, err := ins.ExecContext(ctx, id, ts, c.CPU, int64(c.Mem), int64(c.MemLimit), c.NetRx, c.NetTx, c.BlkRead, c.BlkWrite); err != nil {
					return fmt.Errorf("insert container metrics: %w", err)
				}
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE containers SET state = ? WHERE system_id = ? AND last_seen_at < ? AND state != ?`, StateRemoved, systemID, ts, StateRemoved)
		return err
	})
	return ids, err
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func nonNilSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Containers lists the containers of a system ("" for all systems), without
// removed ones.
func (s *Store) Containers(ctx context.Context, systemID string) ([]Container, error) {
	q := `SELECT ` + containerCols + ` FROM containers WHERE state != ?`
	args := []any{StateRemoved}
	if systemID != "" {
		q += ` AND system_id = ?`
		args = append(args, systemID)
	}
	q += ` ORDER BY name COLLATE NOCASE`
	rows, err := s.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Container
	for rows.Next() {
		c, err := scanContainer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

const containerCols = `id, system_id, docker_id, name, image, state, status, health, restart_count, created, started_at, labels_json, ports_json, last_seen_at, log_storage,
	image_ref, image_id, repo_digests_json, image_version, update_notified`

func scanContainer(row interface{ Scan(...any) error }) (Container, error) {
	var c Container
	var labels, ports, digests string
	err := row.Scan(&c.ID, &c.SystemID, &c.DockerID, &c.Name, &c.Image, &c.State, &c.Status, &c.Health, &c.RestartCount,
		&c.Created, &c.StartedAt, &labels, &ports, &c.LastSeenAt, &c.LogStorage,
		&c.ImageRef, &c.ImageID, &digests, &c.ImageVersion, &c.UpdateNotified)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	_ = json.Unmarshal([]byte(labels), &c.Labels)
	_ = json.Unmarshal([]byte(ports), &c.Ports)
	_ = json.Unmarshal([]byte(digests), &c.RepoDigests)
	return c, err
}

// Container returns one container by id.
func (s *Store) Container(ctx context.Context, id int64) (Container, error) {
	return scanContainer(s.R.QueryRowContext(ctx, `SELECT `+containerCols+` FROM containers WHERE id = ?`, id))
}

// SetContainerLogStorage sets a container's storage override.
func (s *Store) SetContainerLogStorage(ctx context.Context, id int64, mode string) error {
	res, err := s.W.ExecContext(ctx, `UPDATE containers SET log_storage = ? WHERE id = ?`, mode, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// LogStorageOverrides returns container overrides that differ from
// "inherit", keyed by system id then container name.
func (s *Store) LogStorageOverrides(ctx context.Context) (map[string]map[string]string, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT system_id, name, log_storage FROM containers WHERE log_storage != 'inherit'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]string{}
	for rows.Next() {
		var sys, name, mode string
		if err := rows.Scan(&sys, &name, &mode); err != nil {
			return nil, err
		}
		if out[sys] == nil {
			out[sys] = map[string]string{}
		}
		out[sys][name] = mode
	}
	return out, rows.Err()
}

// ContainerIDByName returns the id of a container, or 0 when unknown.
func (s *Store) ContainerIDByName(ctx context.Context, systemID, name string) int64 {
	var id int64
	_ = s.R.QueryRowContext(ctx, `SELECT id FROM containers WHERE system_id = ? AND name = ?`, systemID, name).Scan(&id)
	return id
}

// ContainerInstance is one Docker container that had a container's name.
type ContainerInstance struct {
	DockerID  string `json:"dockerId"`
	Image     string `json:"image"`
	State     string `json:"state"`
	Created   int64  `json:"created"`   // unix seconds, from Docker
	FirstSeen int64  `json:"firstSeen"` // unix ms
	LastSeen  int64  `json:"lastSeen"`  // unix ms; for the current one, now
	Current   bool   `json:"current"`
}

// ContainerInstances lists the Docker containers that had a container's
// name, newest first, the current one marked.
func (s *Store) ContainerInstances(ctx context.Context, containerID int64) ([]ContainerInstance, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT i.docker_id, i.image, CASE WHEN i.docker_id = c.docker_id THEN c.state ELSE i.state END,
		i.created, i.first_seen, CASE WHEN i.docker_id = c.docker_id THEN c.last_seen_at ELSE i.last_seen END, i.docker_id = c.docker_id
		FROM container_instances i JOIN containers c ON c.id = i.container_id
		WHERE i.container_id = ? ORDER BY i.first_seen DESC LIMIT 20`, containerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ContainerInstance{}
	for rows.Next() {
		var x ContainerInstance
		if err := rows.Scan(&x.DockerID, &x.Image, &x.State, &x.Created, &x.FirstSeen, &x.LastSeen, &x.Current); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
