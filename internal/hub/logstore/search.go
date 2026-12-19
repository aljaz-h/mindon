package logstore

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/aljaz-h/mindon/internal/logparse"
)

// Query selects stored lines.
type Query struct {
	Containers []int64 // empty = all
	Text       string  // words (all must match, each as a prefix) or a regex
	Regex      bool
	MinLevel   string   // "" or a level: that level and anything more severe
	Levels     []string // exactly these levels ("" = unknown); empty = any
	Stream     string   // "out", "err" or "" for both
	From, To   int64    // unix ms, inclusive; 0 = unbounded
	Limit      int      // newest lines first; default 500
}

// Result holds matching lines in chronological order.
type Result struct {
	Lines []Line `json:"lines"`
	// More is set when the limit cut the result short.
	More bool `json:"more"`
	// Partial is set when a regex search ran out of time before covering
	// the whole range.
	Partial bool `json:"partial"`
}

// regexBudget bounds a regex scan, which cannot use the full-text index.
const regexBudget = 3 * time.Second

// Search finds lines, newest first, across the day files in range.
func (s *Store) Search(ctx context.Context, q Query) (Result, error) {
	var res Result
	if q.Limit <= 0 || q.Limit > 5000 {
		q.Limit = 500
	}
	if q.To == 0 {
		q.To = time.Now().Add(time.Hour).UnixMilli()
	}
	var re *regexp.Regexp
	match := ""
	if strings.TrimSpace(q.Text) != "" {
		if q.Regex {
			var err error
			if re, err = regexp.Compile(q.Text); err != nil {
				return res, fmt.Errorf("invalid regular expression: %w", err)
			}
		} else if match = FTSQuery(q.Text); match == "" {
			return res, nil
		}
	}
	deadline := time.Now().Add(regexBudget)
	days := s.Days()
	for i := len(days) - 1; i >= 0 && len(res.Lines) < q.Limit; i-- {
		name := days[i]
		if q.From > 0 && name < DayName(q.From) || name > DayName(q.To) {
			continue
		}
		s.mu.Lock()
		d, err := s.open(name, false)
		s.mu.Unlock()
		if err != nil {
			return res, err
		}
		if d == nil {
			continue
		}
		want := q.Limit - len(res.Lines)
		var got []Line
		var more bool
		if re != nil {
			got, more, err = scanRegex(ctx, d.db, q, re, want, deadline)
			if time.Now().After(deadline) {
				res.Partial = true
			}
		} else {
			got, more, err = query(ctx, d.db, q, match, want)
		}
		if err != nil {
			return res, fmt.Errorf("search %s: %w", name, err)
		}
		res.Lines = append(res.Lines, got...)
		if more {
			res.More = true
		}
		if res.Partial {
			break
		}
	}
	if len(res.Lines) >= q.Limit {
		res.More = true
	}
	sort.SliceStable(res.Lines, func(i, j int) bool { return res.Lines[i].TS < res.Lines[j].TS })
	return res, nil
}

func filters(q Query, alias string) (string, []any) {
	var where []string
	var args []any
	where = append(where, alias+"ts BETWEEN ? AND ?")
	args = append(args, q.From, q.To)
	if len(q.Containers) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(q.Containers)), ",")
		where = append(where, alias+"container_id IN ("+ph+")")
		for _, c := range q.Containers {
			args = append(args, c)
		}
	}
	if codes := levelCodes(q); codes != nil {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(codes)), ",")
		where = append(where, alias+"level IN ("+ph+")")
		for _, c := range codes {
			args = append(args, c)
		}
	}
	if q.Stream == "out" || q.Stream == "err" {
		where = append(where, alias+"stream = ?")
		args = append(args, streamCode(q.Stream))
	}
	return strings.Join(where, " AND "), args
}

func query(ctx context.Context, db *sql.DB, q Query, match string, limit int) ([]Line, bool, error) {
	where, args := filters(q, "l.")
	var sqlq string
	if match != "" {
		// Walk the full-text index newest first (rowids follow insertion order).
		// CROSS JOIN pins the join order: without it SQLite may scan a
		// container's lines and run the full-text match once per row.
		sqlq = `SELECT l.container_id, l.ts, l.stream, l.level, l.msg FROM lines_fts f CROSS JOIN lines l ON l.rowid = f.rowid
			WHERE lines_fts MATCH ? AND ` + where + ` ORDER BY f.rowid DESC LIMIT ?`
		args = append([]any{scoped(match, q)}, args...)
	} else {
		sqlq = `SELECT l.container_id, l.ts, l.stream, l.level, l.msg FROM lines l WHERE ` + where + ` ORDER BY l.ts DESC LIMIT ?`
	}
	args = append(args, limit+1)
	rows, err := db.QueryContext(ctx, sqlq, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out, err := scanLines(rows, limit+1)
	if len(out) > limit {
		return out[:limit], true, err
	}
	return out, false, err
}

func scanRegex(ctx context.Context, db *sql.DB, q Query, re *regexp.Regexp, limit int, deadline time.Time) ([]Line, bool, error) {
	where, args := filters(q, "")
	rows, err := db.QueryContext(ctx, `SELECT container_id, ts, stream, level, msg FROM lines WHERE `+where+` ORDER BY ts DESC`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []Line
	n := 0
	for rows.Next() {
		var l Line
		var stream, level int
		if err := rows.Scan(&l.ContainerID, &l.TS, &stream, &level, &l.Msg); err != nil {
			return out, false, err
		}
		if re.MatchString(l.Msg) {
			if len(out) == limit {
				return out, true, nil
			}
			l.Stream, l.Level = streamName(stream), logparse.FromRank(level)
			out = append(out, l)
		}
		if n++; n%4096 == 0 && time.Now().After(deadline) {
			return out, false, nil
		}
	}
	return out, false, rows.Err()
}

func scanLines(rows *sql.Rows, capacity int) ([]Line, error) {
	out := make([]Line, 0, min(capacity, 512))
	for rows.Next() {
		var l Line
		var stream, level int
		if err := rows.Scan(&l.ContainerID, &l.TS, &stream, &level, &l.Msg); err != nil {
			return out, err
		}
		l.Stream, l.Level = streamName(stream), logparse.FromRank(level)
		out = append(out, l)
	}
	return out, rows.Err()
}

// scoped narrows a full-text query to the query's containers and level
// using the indexed tags column.
func scoped(match string, q Query) string {
	out := "msg : (" + match + ")"
	if len(q.Containers) > 0 {
		cs := make([]string, len(q.Containers))
		for i, c := range q.Containers {
			cs[i] = "c" + strconv.FormatInt(c, 10)
		}
		out += " AND tags : (" + strings.Join(cs, " OR ") + ")"
	}
	if codes := levelCodes(q); codes != nil {
		ls := make([]string, len(codes))
		for i, c := range codes {
			ls[i] = "l" + strconv.Itoa(c)
		}
		out += " AND tags : (" + strings.Join(ls, " OR ") + ")"
	}
	return out
}

// levelCodes is the stored level numbers a query allows, or nil for all.
// An explicit set wins over a minimum.
func levelCodes(q Query) []int {
	if len(q.Levels) > 0 {
		seen := map[int]bool{}
		var out []int
		for _, l := range q.Levels {
			if c := logparse.Rank(l); !seen[c] && (c > 0 || l == "") {
				seen[c] = true
				out = append(out, c)
			}
		}
		if len(out) == 0 {
			return []int{-1} // nothing known asked for: match nothing
		}
		return out
	}
	if codes := logparse.AtLeast(q.MinLevel); len(codes) > 0 {
		return codes
	}
	return nil
}

// FTSQuery turns what a user typed into an FTS5 query: every word must
// appear, each matched as a prefix, so "time" finds "timeout". Punctuation
// splits words the same way the index does.
func FTSQuery(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' })
	parts := make([]string, 0, len(words))
	for _, w := range words {
		parts = append(parts, `"`+w+`"*`)
	}
	return strings.Join(parts, " ")
}

// Around returns up to n lines before and n lines from ts for a container,
// for "jump to time".
func (s *Store) Around(ctx context.Context, containerID, ts int64, n int) ([]Line, error) {
	before, err := s.walk(ctx, containerID, ts, n, false)
	if err != nil {
		return nil, err
	}
	after, err := s.walk(ctx, containerID, ts, n, true)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(before)-1; i < j; i, j = i+1, j-1 {
		before[i], before[j] = before[j], before[i]
	}
	return append(before, after...), nil
}

// walk collects up to n lines from ts forwards or backwards across days.
func (s *Store) walk(ctx context.Context, containerID, ts int64, n int, forward bool) ([]Line, error) {
	days := s.Days()
	start := DayName(ts)
	var out []Line
	order := func(i int) int { return i }
	if !forward {
		order = func(i int) int { return len(days) - 1 - i }
	}
	for k := range days {
		name := days[order(k)]
		if (forward && name < start) || (!forward && name > start) {
			continue
		}
		s.mu.Lock()
		d, err := s.open(name, false)
		s.mu.Unlock()
		if err != nil || d == nil {
			continue
		}
		q := `SELECT container_id, ts, stream, level, msg FROM lines WHERE container_id = ? AND ts < ? ORDER BY ts DESC LIMIT ?`
		if forward {
			q = `SELECT container_id, ts, stream, level, msg FROM lines WHERE container_id = ? AND ts >= ? ORDER BY ts ASC LIMIT ?`
		}
		rows, err := d.db.QueryContext(ctx, q, containerID, ts, n-len(out))
		if err != nil {
			return nil, err
		}
		got, err := scanLines(rows, n)
		rows.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
		if len(out) >= n {
			break
		}
	}
	return out, nil
}

// Export writes a container's lines between from and to as plain text.
func (s *Store) Export(ctx context.Context, w io.Writer, containerID, from, to int64) error {
	for _, name := range s.Days() {
		if name < DayName(from) || name > DayName(to) {
			continue
		}
		s.mu.Lock()
		d, err := s.open(name, false)
		s.mu.Unlock()
		if err != nil || d == nil {
			continue
		}
		rows, err := d.db.QueryContext(ctx, `SELECT ts, stream, msg FROM lines WHERE container_id = ? AND ts BETWEEN ? AND ? ORDER BY ts`, containerID, from, to)
		if err != nil {
			return err
		}
		for rows.Next() {
			var ts int64
			var stream int
			var msg string
			if err := rows.Scan(&ts, &stream, &msg); err != nil {
				rows.Close()
				return err
			}
			if _, err := fmt.Fprintf(w, "%s %s %s\n", time.UnixMilli(ts).UTC().Format("2006-01-02T15:04:05.000Z"), streamName(stream), msg); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
	}
	return nil
}
