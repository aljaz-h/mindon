package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ImageState is a container's image as last stored, used to notice when a
// container starts running a different image.
type ImageState struct {
	ImageRef    string
	ImageID     string
	Version     string
	RepoDigests []string
}

// ContainerImages returns the stored image of each container on a system,
// keyed by container name.
func (s *Store) ContainerImages(ctx context.Context, systemID string) (map[string]ImageState, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT name, image_ref, image_id, image_version, repo_digests_json FROM containers WHERE system_id = ?`, systemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ImageState{}
	for rows.Next() {
		var name, digests string
		var st ImageState
		if err := rows.Scan(&name, &st.ImageRef, &st.ImageID, &st.Version, &digests); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(digests), &st.RepoDigests)
		out[name] = st
	}
	return out, rows.Err()
}

// SetUpdateNotified records the registry digest last announced for a container.
func (s *Store) SetUpdateNotified(ctx context.Context, containerID int64, digest string) error {
	_, err := s.W.ExecContext(ctx, `UPDATE containers SET update_notified = ? WHERE id = ?`, digest, containerID)
	return err
}

// ImageCheck is the registry's last answer for one image reference.
type ImageCheck struct {
	Ref    string `json:"ref"`
	Digest string `json:"digest"`
	// Version is the version label of the image at VersionDigest.
	Version       string `json:"version"`
	VersionDigest string `json:"versionDigest"`
	CheckedAt     int64  `json:"checkedAt"`
	ChangedAt     int64  `json:"changedAt"`
	Error         string `json:"error"`
}

// ImageChecks returns every stored check keyed by reference.
func (s *Store) ImageChecks(ctx context.Context) (map[string]ImageCheck, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT ref, digest, version, version_digest, checked_at, changed_at, error FROM image_checks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ImageCheck{}
	for rows.Next() {
		var c ImageCheck
		if err := rows.Scan(&c.Ref, &c.Digest, &c.Version, &c.VersionDigest, &c.CheckedAt, &c.ChangedAt, &c.Error); err != nil {
			return nil, err
		}
		out[c.Ref] = c
	}
	return out, rows.Err()
}

// SaveImageCheck stores a check result. A failed check keeps the last good
// digest, so an outage at the registry doesn't hide a known update.
func (s *Store) SaveImageCheck(ctx context.Context, c ImageCheck) error {
	_, err := s.W.ExecContext(ctx, `INSERT INTO image_checks (ref, digest, version, version_digest, checked_at, changed_at, error) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(ref) DO UPDATE SET
		  changed_at = CASE WHEN excluded.digest != '' AND excluded.digest != image_checks.digest THEN excluded.checked_at ELSE image_checks.changed_at END,
		  digest = CASE WHEN excluded.digest != '' THEN excluded.digest ELSE image_checks.digest END,
		  version = CASE WHEN excluded.version_digest != '' THEN excluded.version ELSE image_checks.version END,
		  version_digest = CASE WHEN excluded.version_digest != '' THEN excluded.version_digest ELSE image_checks.version_digest END,
		  checked_at = excluded.checked_at, error = excluded.error`,
		c.Ref, c.Digest, c.Version, c.VersionDigest, c.CheckedAt, c.CheckedAt, c.Error)
	return err
}

// PruneImageChecks deletes checks for references no container uses.
func (s *Store) PruneImageChecks(ctx context.Context, keep map[string]bool) error {
	checks, err := s.ImageChecks(ctx)
	if err != nil {
		return err
	}
	for ref := range checks {
		if !keep[ref] {
			if _, err := s.W.ExecContext(ctx, `DELETE FROM image_checks WHERE ref = ?`, ref); err != nil {
				return err
			}
		}
	}
	return nil
}

// Registry is a registry with saved credentials. Secret stays sealed.
type Registry struct {
	ID        int64  `json:"id"`
	Host      string `json:"host"`
	Username  string `json:"username"`
	Secret    string `json:"-"`
	HasSecret bool   `json:"hasSecret"`
	Insecure  bool   `json:"insecure"`
	CreatedAt int64  `json:"createdAt"`
}

// Registries lists registries with credentials.
func (s *Store) Registries(ctx context.Context) ([]Registry, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, host, username, secret, insecure, created_at FROM registries ORDER BY host`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Registry{}
	for rows.Next() {
		var r Registry
		if err := rows.Scan(&r.ID, &r.Host, &r.Username, &r.Secret, &r.Insecure, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.HasSecret = r.Secret != ""
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveRegistry creates (ID 0) or updates a registry. An empty Secret on
// update keeps the stored one.
func (s *Store) SaveRegistry(ctx context.Context, r Registry) (Registry, error) {
	if r.ID == 0 {
		r.CreatedAt = now()
		res, err := s.W.ExecContext(ctx, `INSERT INTO registries (host, username, secret, insecure, created_at) VALUES (?, ?, ?, ?, ?)`,
			r.Host, r.Username, r.Secret, r.Insecure, r.CreatedAt)
		if err != nil {
			return r, err
		}
		r.ID, _ = res.LastInsertId()
	} else {
		res, err := s.W.ExecContext(ctx, `UPDATE registries SET host = ?, username = ?, secret = CASE WHEN ? != '' THEN ? ELSE secret END, insecure = ? WHERE id = ?`,
			r.Host, r.Username, r.Secret, r.Secret, r.Insecure, r.ID)
		if err != nil {
			return r, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return r, ErrNotFound
		}
	}
	list, err := s.Registries(ctx)
	if err != nil {
		return r, err
	}
	for _, x := range list {
		if x.ID == r.ID {
			return x, nil
		}
	}
	return r, ErrNotFound
}

// DeleteRegistry removes a registry's credentials.
func (s *Store) DeleteRegistry(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM registries WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RegistryByHost returns the registry saved for host.
func (s *Store) RegistryByHost(ctx context.Context, host string) (Registry, error) {
	var r Registry
	err := s.R.QueryRowContext(ctx, `SELECT id, host, username, secret, insecure, created_at FROM registries WHERE host = ?`, host).
		Scan(&r.ID, &r.Host, &r.Username, &r.Secret, &r.Insecure, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	r.HasSecret = r.Secret != ""
	return r, err
}
