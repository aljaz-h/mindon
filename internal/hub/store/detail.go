package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SaveHostDetail writes one minute of detail series for a system.
func (s *Store) SaveHostDetail(ctx context.Context, systemID string, ts int64, values map[string]float64) error {
	if len(values) == 0 {
		return nil
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO metrics_detail_1m (system_id, key, ts, value) VALUES (?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for k, v := range values {
			if _, err := stmt.ExecContext(ctx, systemID, k, ts, v); err != nil {
				return fmt.Errorf("insert detail: %w", err)
			}
		}
		return nil
	})
}

// detailRollup folds minutes into hours: counters ("...Total") keep their
// highest value, everything else its average.
const detailRollup = `INSERT OR REPLACE INTO metrics_detail_1h (system_id, key, ts, value)
	SELECT system_id, key, (ts / %[1]d) * %[1]d AS b, CASE WHEN key LIKE '%%Total' THEN max(value) ELSE avg(value) END
	FROM metrics_detail_1m WHERE ts >= ? AND ts < ? GROUP BY system_id, key, b`

// DetailSeries is a group of detail series on one time axis.
type DetailSeries struct {
	TS     []int64               `json:"ts"`
	Series map[string][]*float64 `json:"series"`
}

// detailBucket picks a bucket so a range has at most about 300 points, never
// finer than the stored minute.
func detailBucket(r Range) int64 {
	for _, c := range []time.Duration{time.Minute, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour} {
		if r.Span/c <= 300 {
			return c.Milliseconds()
		}
	}
	return (6 * time.Hour).Milliseconds()
}

// DetailSeries returns the detail series of a system whose key starts with
// prefix (like "cpu|", "core|", "disk|sda|", "fs|" or "net|"), for a range
// ending at `at`. Ranges up to a day read minutes; longer ones hours, with
// the newest hour filled from minutes.
func (s *Store) DetailSeries(ctx context.Context, systemID, prefix string, r Range, at time.Time) (DetailSeries, error) {
	out := DetailSeries{TS: []int64{}, Series: map[string][]*float64{}}
	bucket := detailBucket(r)
	from := at.Add(-r.Span).UnixMilli()
	cells := map[int64]map[string]float64{}
	read := func(table string, since int64) (int64, error) {
		q := fmt.Sprintf(`SELECT key, (ts / %[1]d) * %[1]d AS b, CASE WHEN key LIKE '%%Total' THEN max(value) ELSE avg(value) END
			FROM %[2]s WHERE system_id = ? AND key >= ? AND key < ? AND ts >= ? GROUP BY key, b`, bucket, table)
		rows, err := s.R.QueryContext(ctx, q, systemID, prefix, prefix+"\xff", since)
		if err != nil {
			return 0, fmt.Errorf("detail series: %w", err)
		}
		defer rows.Close()
		last := int64(0)
		for rows.Next() {
			var key string
			var b int64
			var v float64
			if err := rows.Scan(&key, &b, &v); err != nil {
				return 0, err
			}
			if cells[b] == nil {
				cells[b] = map[string]float64{}
			}
			cells[b][key] = v
			last = max(last, b)
		}
		return last, rows.Err()
	}
	if r.Span <= 24*time.Hour {
		if _, err := read("metrics_detail_1m", from); err != nil {
			return out, err
		}
	} else {
		last, err := read("metrics_detail_1h", from)
		if err != nil {
			return out, err
		}
		tail := from
		if last > 0 {
			tail = last + bucket
		}
		if _, err := read("metrics_detail_1m", tail); err != nil {
			return out, err
		}
	}
	keys := map[string]bool{}
	for b, kv := range cells {
		out.TS = append(out.TS, b)
		for k := range kv {
			keys[k] = true
		}
	}
	slices.Sort(out.TS)
	for k := range keys {
		vals := make([]*float64, len(out.TS))
		for i, b := range out.TS {
			if v, ok := cells[b][k]; ok {
				vals[i] = &v
			}
		}
		out.Series[k] = vals
	}
	return out, nil
}

// DetailKeys lists the distinct keys a system has with a prefix in the last
// day, to find its disks, filesystems and interfaces.
func (s *Store) DetailKeys(ctx context.Context, systemID, prefix string, at time.Time) ([]string, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT DISTINCT key FROM metrics_detail_1m WHERE system_id = ? AND key >= ? AND key < ? AND ts >= ?`,
		systemID, prefix, prefix+"\xff", at.Add(-24*time.Hour).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	slices.SortFunc(out, strings.Compare)
	return out, rows.Err()
}

// rollupDetail folds finished hours of detail minutes into hours, redoing
// the last hour it did to pick up late minutes.
func (s *Store) rollupDetail(ctx context.Context, upto int64) error {
	from := int64(0)
	if v, err := s.GetKV(ctx, "rollup_detail_1h"); err == nil {
		last, _ := strconv.ParseInt(v, 10, 64)
		from = max(0, last-hourMs)
	}
	if upto <= from {
		return nil
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(detailRollup, hourMs), from, upto); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, "rollup_detail_1h", strconv.FormatInt(upto, 10))
		return err
	})
}
