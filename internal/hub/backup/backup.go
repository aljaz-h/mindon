// Package backup exports and restores the hub's database, on demand and on
// a schedule, to a folder or an S3-compatible bucket.
package backup

import (
	"bufio"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // validating uploaded backups

	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Settings are the scheduled-backup options, stored in kv "backup".
type Settings struct {
	Enabled    bool   `json:"enabled"`
	EveryHours int    `json:"everyHours"`
	Keep       int    `json:"keep"`
	Target     string `json:"target"` // folder or s3
	Folder     string `json:"folder"`
	S3         S3     `json:"s3"`
}

// Defaults: daily, a week of copies, in /data/backups.
func defaults(dataDir string) Settings {
	return Settings{EveryHours: 24, Keep: 7, Target: "folder", Folder: filepath.Join(dataDir, "backups")}
}

const (
	kvKey      = "backup"
	namePrefix = "mindon-"
	nameSuffix = ".db.gz"
	// PendingName is where an uploaded backup waits for the next start.
	PendingName = "restore-pending.db"
)

// Service runs backups. Only one runs at a time.
type Service struct {
	st      *store.Store
	box     *secretbox.Box
	dataDir string
	log     *slog.Logger
	run     sync.Mutex
	now     func() time.Time
}

// New creates the service.
func New(st *store.Store, box *secretbox.Box, dataDir string, log *slog.Logger) *Service {
	return &Service{st: st, box: box, dataDir: dataDir, log: log, now: time.Now}
}

// Settings returns the settings with the S3 secret still sealed.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	out := defaults(s.dataDir)
	raw, err := s.st.GetKV(ctx, kvKey)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return defaults(s.dataDir), fmt.Errorf("backup settings: %w", err)
	}
	return out, nil
}

// Save validates and stores settings. An empty S3 secret keeps the old one;
// a new one is sealed.
func (s *Service) Save(ctx context.Context, in Settings) (Settings, error) {
	old, _ := s.Settings(ctx)
	if in.EveryHours < 1 || in.EveryHours > 24*30 {
		return in, errors.New("back up every 1 to 720 hours")
	}
	if in.Keep < 1 || in.Keep > 1000 {
		return in, errors.New("keep between 1 and 1000 copies")
	}
	switch in.Target {
	case "folder":
		if in.Folder == "" {
			in.Folder = defaults(s.dataDir).Folder
		}
		if !filepath.IsAbs(in.Folder) {
			return in, errors.New("use an absolute folder path, e.g. /data/backups")
		}
	case "s3":
		if in.S3.SecretKey == "" {
			in.S3.SecretKey = old.S3.SecretKey
		} else {
			sealed, err := s.box.Seal([]byte(in.S3.SecretKey))
			if err != nil {
				return in, err
			}
			in.S3.SecretKey = sealed
		}
		check := in.S3
		check.SecretKey = "x"
		if _, err := newS3(check); err != nil {
			return in, err
		}
	default:
		return in, errors.New("target must be folder or s3")
	}
	b, _ := json.Marshal(in)
	return in, s.st.SetKV(ctx, kvKey, string(b))
}

// Snapshot writes a gzip-compressed copy of the database to w.
func (s *Service) Snapshot(ctx context.Context, w io.Writer) (int64, error) {
	dir, err := os.MkdirTemp(s.dataDir, ".backup-")
	if err != nil {
		return 0, fmt.Errorf("temp dir: %w", err)
	}
	defer os.RemoveAll(dir)
	raw := filepath.Join(dir, "mindon.db")
	if err := s.st.SnapshotTo(ctx, raw); err != nil {
		return 0, err
	}
	f, err := os.Open(raw)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	cw := &countWriter{w: w}
	gz, _ := gzip.NewWriterLevel(cw, gzip.BestSpeed)
	if _, err := io.Copy(gz, f); err != nil {
		return 0, err
	}
	if err := gz.Close(); err != nil {
		return 0, err
	}
	return cw.n, nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// FileName is the name of a backup taken at t.
func FileName(t time.Time) string {
	return namePrefix + t.UTC().Format("20060102-150405") + nameSuffix
}

// RunNow takes a backup to the configured target and prunes old copies.
func (s *Service) RunNow(ctx context.Context) (store.BackupRun, error) {
	if !s.run.TryLock() {
		return store.BackupRun{}, errors.New("a backup is already running")
	}
	defer s.run.Unlock()
	set, err := s.Settings(ctx)
	if err != nil {
		return store.BackupRun{}, err
	}
	name := FileName(s.now())
	run := store.BackupRun{Target: set.Target, Name: name, StartedAt: s.now().UnixMilli()}
	run.ID, err = s.st.StartBackup(ctx, set.Target, name)
	if err != nil {
		return run, err
	}
	run.Size, err = s.write(ctx, set, name)
	if err == nil {
		if perr := s.prune(ctx, set); perr != nil {
			s.log.Warn("backup prune", "err", perr)
		}
	}
	msg := ""
	if err != nil {
		msg = err.Error()
		s.log.Warn("backup failed", "target", set.Target, "err", err)
	} else {
		s.log.Info("backup done", "target", set.Target, "name", name, "bytes", run.Size)
	}
	if ferr := s.st.FinishBackup(context.WithoutCancel(ctx), run.ID, run.Size, msg); ferr != nil {
		s.log.Warn("record backup", "err", ferr)
	}
	run.OK, run.Error, run.FinishedAt = err == nil, msg, s.now().UnixMilli()
	return run, err
}

func (s *Service) write(ctx context.Context, set Settings, name string) (int64, error) {
	switch set.Target {
	case "s3":
		c, err := s.s3(set)
		if err != nil {
			return 0, err
		}
		tmp, err := os.CreateTemp(s.dataDir, ".backup-*.gz")
		if err != nil {
			return 0, err
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		n, err := s.Snapshot(ctx, tmp)
		if err != nil {
			return 0, err
		}
		if err := tmp.Sync(); err != nil {
			return 0, err
		}
		return n, c.Put(ctx, name, tmp.Name())
	default:
		if err := os.MkdirAll(set.Folder, 0o750); err != nil {
			return 0, fmt.Errorf("create %s: %w", set.Folder, err)
		}
		final := filepath.Join(set.Folder, name)
		tmp := final + ".partial"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return 0, err
		}
		n, err := s.Snapshot(ctx, f)
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(tmp)
			return 0, err
		}
		return n, os.Rename(tmp, final)
	}
}

func (s *Service) s3(set Settings) (*s3Client, error) {
	cfg := set.S3
	if cfg.SecretKey != "" {
		plain, err := s.box.Open(cfg.SecretKey)
		if err != nil {
			return nil, err
		}
		cfg.SecretKey = string(plain)
	}
	return newS3(cfg)
}

// prune keeps the newest Keep backups. Only files named like ours are
// touched, so a shared folder or bucket is safe.
func (s *Service) prune(ctx context.Context, set Settings) error {
	var names []string
	var del func(string) error
	switch set.Target {
	case "s3":
		c, err := s.s3(set)
		if err != nil {
			return err
		}
		if names, err = c.List(ctx, namePrefix); err != nil {
			return err
		}
		del = func(n string) error { return c.Delete(ctx, n) }
	default:
		entries, err := os.ReadDir(set.Folder)
		if err != nil {
			return err
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		del = func(n string) error { return os.Remove(filepath.Join(set.Folder, n)) }
	}
	var ours []string
	for _, n := range names {
		if strings.HasPrefix(n, namePrefix) && strings.HasSuffix(n, nameSuffix) && !strings.Contains(n, "/") {
			ours = append(ours, n)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ours))) // names sort by time
	var errs []error
	for i, n := range ours {
		if i >= set.Keep {
			errs = append(errs, del(n))
		}
	}
	return errors.Join(errs...)
}

// Run takes scheduled backups until ctx ends. It checks every minute, so a
// hub that was down catches up soon after it starts.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		set, err := s.Settings(ctx)
		if err != nil || !set.Enabled {
			continue
		}
		last, err := s.st.LastBackupStart(ctx)
		if err != nil || s.now().Sub(time.UnixMilli(last)) < time.Duration(set.EveryHours)*time.Hour {
			continue
		}
		_, _ = s.RunNow(ctx)
	}
}

// ErrNotBackup is returned for uploads that are not a Mindon database.
var ErrNotBackup = errors.New("this file is not a Mindon backup")

// StageRestore validates an uploaded backup (gzip or plain SQLite) and puts
// it where the next start picks it up.
func StageRestore(ctx context.Context, dataDir string, r io.Reader) error {
	br := bufio.NewReader(r)
	var src io.Reader = br
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return ErrNotBackup
		}
		defer gz.Close()
		src = gz
	}
	tmp, err := os.CreateTemp(dataDir, ".restore-*.db")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return fmt.Errorf("read upload: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := Validate(ctx, tmp.Name()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dataDir, PendingName))
}

// Validate checks that path is an intact Mindon database this build can
// run (same or older schema).
func Validate(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	head := make([]byte, 16)
	_, err = io.ReadFull(f, head)
	f.Close()
	if err != nil || string(head) != "SQLite format 3\x00" {
		return ErrNotBackup
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var check string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		return fmt.Errorf("the backup is damaged (%s)", firstNonEmpty(check, fmt.Sprint(err)))
	}
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return ErrNotBackup
	}
	defer rows.Close()
	known := store.MigrationVersions()
	n := 0
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return err
		}
		if !slices.Contains(known, v) {
			return fmt.Errorf("the backup is from a newer Mindon (schema %s): update the hub first", v)
		}
		n++
	}
	if n == 0 {
		return ErrNotBackup
	}
	var users int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&users); err != nil {
		return ErrNotBackup
	}
	return rows.Err()
}

// ApplyPending swaps in a staged restore before the database is opened. The
// replaced database is kept next to it. It reports whether a restore ran.
func ApplyPending(dataDir, dbPath string, now time.Time) (bool, error) {
	pending := filepath.Join(dataDir, PendingName)
	if _, err := os.Stat(pending); err != nil {
		return false, nil
	}
	// The old database moves aside with its write-ahead log, intact.
	keep := dbPath + ".before-restore-" + now.UTC().Format("20060102-150405")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Rename(dbPath+suffix, keep+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("keep old database: %w", err)
		}
	}
	if err := os.Rename(pending, dbPath); err != nil {
		return false, fmt.Errorf("restore: %w", err)
	}
	return true, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
