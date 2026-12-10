package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// MigrationVersions lists the schema versions this build knows.
func MigrationVersions() []string {
	files, _ := fs.Glob(migrationFS, "migrations/*.sql")
	sort.Strings(files)
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = strings.TrimSuffix(filepath.Base(f), ".sql")
	}
	return out
}

// SnapshotTo writes a consistent copy of the database to path (which must
// not exist) while the hub keeps running.
func (s *Store) SnapshotTo(ctx context.Context, path string) error {
	if _, err := s.W.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("snapshot database: %w", err)
	}
	return nil
}

// BackupRun is one scheduled or manual backup.
type BackupRun struct {
	ID         int64  `json:"id"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt"`
	Target     string `json:"target"`
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
}

// StartBackup records a backup in progress.
func (s *Store) StartBackup(ctx context.Context, target, name string) (int64, error) {
	res, err := s.W.ExecContext(ctx, `INSERT INTO backups (started_at, target, name) VALUES (?, ?, ?)`, now(), target, name)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishBackup records how a backup ended.
func (s *Store) FinishBackup(ctx context.Context, id, size int64, errMsg string) error {
	_, err := s.W.ExecContext(ctx, `UPDATE backups SET finished_at = ?, size = ?, ok = ?, error = ? WHERE id = ?`,
		now(), size, errMsg == "", truncateStr(errMsg, 500), id)
	if err != nil {
		return err
	}
	// Keep the history short.
	_, err = s.W.ExecContext(ctx, `DELETE FROM backups WHERE id <= (SELECT id FROM backups ORDER BY id DESC LIMIT 1 OFFSET 100)`)
	return err
}

// Backups returns recent backups, newest first.
func (s *Store) Backups(ctx context.Context, limit int) ([]BackupRun, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, started_at, finished_at, target, name, size, ok, error FROM backups ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BackupRun{}
	for rows.Next() {
		var b BackupRun
		if err := rows.Scan(&b.ID, &b.StartedAt, &b.FinishedAt, &b.Target, &b.Name, &b.Size, &b.OK, &b.Error); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// LastBackupStart is when the most recent backup began (0 if never).
func (s *Store) LastBackupStart(ctx context.Context) (int64, error) {
	var t sql.NullInt64
	err := s.R.QueryRowContext(ctx, `SELECT max(started_at) FROM backups`).Scan(&t)
	return t.Int64, err
}
