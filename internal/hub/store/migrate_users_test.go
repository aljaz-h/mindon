package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// A database from 0.6.0 (migrations up to 0006) with an account, a session,
// an API key and recovery codes upgrades to usernames without losing any.
func TestUsernameMigrationKeepsAccounts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mindon.db")
	old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	files, _ := fs.Glob(migrationFS, "migrations/*.sql")
	sort.Strings(files)
	for _, f := range files {
		v := strings.TrimSuffix(filepath.Base(f), ".sql")
		if v >= "0007" {
			break
		}
		body, _ := migrationFS.ReadFile(f)
		if _, err := old.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		old.Exec(`INSERT INTO schema_migrations VALUES (?, 0)`, v)
	}
	for _, q := range []string{
		`INSERT INTO users (id, email, name, password_hash, role, created_at, totp_enabled) VALUES (1, 'Admin@Example.com', 'Al', 'hash', 'admin', 1, 1)`,
		`INSERT INTO sessions (token_hash, user_id, csrf, created_at, expires_at, last_seen_at) VALUES ('s1', 1, 'c', 1, 9999999999999, 1)`,
		`INSERT INTO api_keys (user_id, name, prefix, token_hash, role, created_at) VALUES (1, 'grafana', 'mdk_ab', 'k1', 'viewer', 1)`,
		`INSERT INTO recovery_codes (user_id, code_hash) VALUES (1, 'r1')`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	u, err := s.UserByLogin(ctx, "admin@example.com")
	if err != nil || u.Username != "Admin@Example.com" || u.Email != "Admin@Example.com" || !u.TOTPEnabled || u.PasswordHash != "hash" {
		t.Fatalf("user after migration: %+v %v", u, err)
	}
	if _, err := s.SessionByHash(ctx, "s1"); err != nil {
		t.Fatalf("session lost: %v", err)
	}
	var n int
	s.R.QueryRow(`SELECT (SELECT count(*) FROM api_keys) + (SELECT count(*) FROM recovery_codes)`).Scan(&n)
	if n != 2 {
		t.Fatalf("keys and codes after migration: %d", n)
	}
	var fk int
	s.W.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Fatal("foreign keys left off after the migration")
	}
	// Deleting the user still cascades: the references point at the new table.
	if _, err := s.W.Exec(`DELETE FROM users WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	s.R.QueryRow(`SELECT (SELECT count(*) FROM api_keys) + (SELECT count(*) FROM sessions)`).Scan(&n)
	if n != 0 {
		t.Fatalf("cascade broken after rebuild: %d rows left", n)
	}
}

func TestContainerCPUHistoryMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mindon.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO systems (id, name, cores, created_at) VALUES ('big', 'big', 8, 1), ('old', 'old', 0, 1)`,
		`INSERT INTO containers (id, system_id, docker_id, name, last_seen_at, created_at) VALUES (1, 'big', 'a', 'mq', 1, 1), (2, 'old', 'b', 'x', 1, 1)`,
		`INSERT INTO metrics_container_raw VALUES (1, 1, 29.6, 1, 1, 0, 0, 0, 0), (2, 1, 50, 1, 1, 0, 0, 0, 0)`,
		`INSERT INTO metrics_container_1h (container_id, ts, cpu, cpu_max) VALUES (1, 1, 80, 160)`,
		`DELETE FROM schema_migrations WHERE version LIKE '%0011%' OR version = '11'`,
	} {
		if _, err := s.W.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	if s, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var a, b, h, hm float64
	_ = s.R.QueryRow(`SELECT (SELECT cpu FROM metrics_container_raw WHERE container_id = 1), (SELECT cpu FROM metrics_container_raw WHERE container_id = 2), cpu, cpu_max FROM metrics_container_1h`).Scan(&a, &b, &h, &hm)
	if a != 3.7 || b != 50 || h != 10 || hm != 20 {
		t.Fatalf("raw %v, unknown cores %v, hourly %v max %v", a, b, h, hm)
	}
}
