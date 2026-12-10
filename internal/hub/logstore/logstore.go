// Package logstore keeps container log lines in one SQLite file per day
// (logs/YYYY-MM-DD.db) with an FTS5 index on the message. Retention deletes
// whole files, which is instant and returns the space immediately.
package logstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite with FTS5

	"github.com/aljaz-h/mindon/internal/logparse"
)

const schema = `
CREATE TABLE IF NOT EXISTS lines (
  container_id INTEGER NOT NULL,
  ts           INTEGER NOT NULL,
  stream       INTEGER NOT NULL,
  level        INTEGER NOT NULL,
  msg          TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS lines_ct ON lines(container_id, ts);
CREATE VIRTUAL TABLE IF NOT EXISTS lines_fts USING fts5(msg, tags, content='', tokenize='unicode61');
`

// tags are indexed next to the message ("c12 l4": container 12, level
// error) so a search scoped to a container or level intersects posting
// lists inside the index instead of checking rows one by one. The index is
// contentless: messages are read from the lines table.
func tags(containerID int64, level int) string {
	return "c" + strconv.FormatInt(containerID, 10) + " l" + strconv.Itoa(level)
}

// Line is one stored log line.
type Line struct {
	ContainerID int64  `json:"containerId"`
	TS          int64  `json:"ts"`
	Stream      string `json:"s"`
	Level       string `json:"l,omitempty"`
	Msg         string `json:"m"`
}

// Store manages the day files in one directory.
type Store struct {
	dir      string
	capBytes atomic.Int64

	mu   sync.Mutex // guards days and serialises writes
	days map[string]*day
}

type day struct {
	name    string
	db      *sql.DB
	capped  bool
	lastUse time.Time
}

// Open prepares the directory. dailyCap limits each day file (0 = no limit).
func Open(dir string, dailyCap int64) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	s := &Store{dir: dir, days: map[string]*day{}}
	s.capBytes.Store(dailyCap)
	return s, nil
}

// SetCap changes the per-day size cap in bytes (0 = no limit).
func (s *Store) SetCap(b int64) { s.capBytes.Store(b) }

// Close closes every open day file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for k, d := range s.days {
		errs = append(errs, d.db.Close())
		delete(s.days, k)
	}
	return errors.Join(errs...)
}

// DayName is the file name (without extension) for a timestamp, in UTC.
func DayName(ts int64) string { return time.UnixMilli(ts).UTC().Format(time.DateOnly) }

func (s *Store) path(name string) string { return filepath.Join(s.dir, name+".db") }

// open returns the handle for a day; create=false returns nil for missing
// files. Callers hold s.mu.
func (s *Store) open(name string, create bool) (*day, error) {
	if d, ok := s.days[name]; ok {
		d.lastUse = time.Now()
		return d, nil
	}
	p := s.path(name)
	if !create {
		if _, err := os.Stat(p); err != nil {
			return nil, nil
		}
	}
	dsn := "file:" + filepath.ToSlash(p) + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("prepare %s: %w", name, err)
	}
	d := &day{name: name, db: db, lastUse: time.Now()}
	s.days[name] = d
	return d, nil
}

// Size is the bytes a day uses on disk, including its write-ahead log.
func (s *Store) Size(name string) int64 {
	var n int64
	for _, suffix := range []string{".db", ".db-wal"} {
		if fi, err := os.Stat(filepath.Join(s.dir, name+suffix)); err == nil {
			n += fi.Size()
		}
	}
	return n
}

// AppendResult says what Append did.
type AppendResult struct {
	Stored  int
	Dropped int
	// NewlyCapped lists days that reached the size cap during this call.
	NewlyCapped []string
}

func streamCode(s string) int {
	if s == "err" {
		return 1
	}
	return 0
}

func streamName(c int) string {
	if c == 1 {
		return "err"
	}
	return "out"
}

// Append stores lines, grouped into their day files. Lines for a day that
// has reached the size cap are dropped.
func (s *Store) Append(ctx context.Context, lines []Line) (AppendResult, error) {
	var res AppendResult
	byDay := map[string][]Line{}
	for _, l := range lines {
		n := DayName(l.TS)
		byDay[n] = append(byDay[n], l)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	capB := s.capBytes.Load()
	for name, ls := range byDay {
		d, err := s.open(name, true)
		if err != nil {
			return res, err
		}
		if capB > 0 && s.Size(name) >= capB {
			if !d.capped {
				d.capped = true
				res.NewlyCapped = append(res.NewlyCapped, name)
			}
			res.Dropped += len(ls)
			continue
		}
		if err := insert(ctx, d.db, ls); err != nil {
			return res, fmt.Errorf("store logs for %s: %w", name, err)
		}
		res.Stored += len(ls)
	}
	return res, nil
}

func insert(ctx context.Context, db *sql.DB, ls []Line) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ins, err := tx.PrepareContext(ctx, `INSERT INTO lines (container_id, ts, stream, level, msg) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	fts, err := tx.PrepareContext(ctx, `INSERT INTO lines_fts (rowid, msg, tags) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer fts.Close()
	for _, l := range ls {
		lvl := logparse.Rank(l.Level)
		r, err := ins.ExecContext(ctx, l.ContainerID, l.TS, streamCode(l.Stream), lvl, l.Msg)
		if err != nil {
			return err
		}
		id, _ := r.LastInsertId()
		if _, err := fts.ExecContext(ctx, id, l.Msg, tags(l.ContainerID, lvl)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Days lists the stored days, oldest first.
func (s *Store) Days() []string {
	files, _ := filepath.Glob(filepath.Join(s.dir, "????-??-??.db"))
	out := make([]string, 0, len(files))
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".db")
		if _, err := time.Parse(time.DateOnly, name); err == nil {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// DayStat describes one stored day.
type DayStat struct {
	Day    string `json:"day"`
	Bytes  int64  `json:"bytes"`
	Capped bool   `json:"capped"`
}

// Stats lists every stored day with its size.
func (s *Store) Stats() []DayStat {
	days := s.Days()
	out := make([]DayStat, 0, len(days))
	capB := s.capBytes.Load()
	for _, d := range days {
		b := s.Size(d)
		out = append(out, DayStat{Day: d, Bytes: b, Capped: capB > 0 && b >= capB})
	}
	return out
}

// Prune deletes day files older than keepDays (today counts as one) and
// closes handles that have not been used for a while.
func (s *Store) Prune(now time.Time, keepDays int) (deleted []string, err error) {
	cutoff := now.UTC().AddDate(0, 0, -(keepDays - 1)).Format(time.DateOnly)
	today := now.UTC().Format(time.DateOnly)
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, d := range s.days {
		if name < cutoff || (name != today && time.Since(d.lastUse) > 10*time.Minute) {
			_ = d.db.Close()
			delete(s.days, name)
		}
	}
	for _, name := range s.Days() {
		if name >= cutoff {
			continue
		}
		for _, suffix := range []string{".db", ".db-wal", ".db-shm"} {
			if e := os.Remove(filepath.Join(s.dir, name+suffix)); e != nil && !os.IsNotExist(e) {
				err = errors.Join(err, e)
			}
		}
		deleted = append(deleted, name)
	}
	return deleted, err
}

// Last returns the newest stored timestamp of a container on or before the
// given day and the day before it (0 if none). Used to resume streams
// without storing lines twice.
func (s *Store) Last(ctx context.Context, containerID int64, now time.Time) int64 {
	for _, t := range []time.Time{now, now.AddDate(0, 0, -1)} {
		s.mu.Lock()
		d, err := s.open(DayName(t.UnixMilli()), false)
		s.mu.Unlock()
		if err != nil || d == nil {
			continue
		}
		var ts sql.NullInt64
		if d.db.QueryRowContext(ctx, `SELECT max(ts) FROM lines WHERE container_id = ?`, containerID).Scan(&ts) == nil && ts.Valid {
			return ts.Int64
		}
	}
	return 0
}
