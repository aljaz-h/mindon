package logstore

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAppendSearchAround(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	day1 := time.Date(2026, 12, 8, 23, 59, 0, 0, time.UTC).UnixMilli()
	day2 := time.Date(2026, 12, 9, 0, 1, 0, 0, time.UTC).UnixMilli()
	lines := []Line{
		{ContainerID: 1, TS: day1, Stream: "out", Level: "info", Msg: "GET /v1/albums 200 18ms"},
		{ContainerID: 1, TS: day1 + 1000, Stream: "out", Level: "error", Msg: "request timeout after 30000ms: GET /v1/photos"},
		{ContainerID: 2, TS: day1 + 2000, Stream: "out", Level: "warn", Msg: "slow query timeout soon"},
		{ContainerID: 1, TS: day2, Stream: "err", Level: "error", Msg: "container killed: exit code 137 (OOMKilled)"},
	}
	res, err := s.Append(ctx, lines)
	if err != nil || res.Stored != 4 {
		t.Fatalf("append: %+v %v", res, err)
	}
	if got := s.Days(); len(got) != 2 || got[0] != "2026-12-08" {
		t.Fatalf("days = %v", got)
	}

	r, err := s.Search(ctx, Query{Text: "time"})
	if err != nil || len(r.Lines) != 2 {
		t.Fatalf("prefix search: %+v %v", r, err)
	}
	r, _ = s.Search(ctx, Query{Text: "time", Containers: []int64{1}})
	if len(r.Lines) != 1 || r.Lines[0].Level != "error" {
		t.Fatalf("container filter: %+v", r)
	}
	r, _ = s.Search(ctx, Query{Text: `OOM\w+`, Regex: true})
	if len(r.Lines) != 1 || r.Lines[0].Stream != "err" {
		t.Fatalf("regex: %+v", r)
	}
	r, _ = s.Search(ctx, Query{MinLevel: "warn"})
	if len(r.Lines) != 3 || r.Lines[0].TS > r.Lines[2].TS {
		t.Fatalf("level filter or order: %+v", r)
	}
	r, _ = s.Search(ctx, Query{Limit: 2})
	if len(r.Lines) != 2 || !r.More || r.Lines[1].TS != day2 {
		t.Fatalf("limit should keep the newest: %+v", r)
	}

	around, err := s.Around(ctx, 1, day1+500, 5)
	if err != nil || len(around) != 3 || around[0].TS != day1 || around[2].TS != day2 {
		t.Fatalf("around: %+v %v", around, err)
	}

	var buf bytes.Buffer
	if err := s.Export(ctx, &buf, 1, day1, day2); err != nil || strings.Count(buf.String(), "\n") != 3 {
		t.Fatalf("export: %q %v", buf.String(), err)
	}
	if last := s.Last(ctx, 1, time.UnixMilli(day2)); last != day2 {
		t.Fatalf("last = %d", last)
	}

	deleted, err := s.Prune(time.UnixMilli(day2), 1)
	if err != nil || len(deleted) != 1 || deleted[0] != "2026-12-08" {
		t.Fatalf("prune: %v %v", deleted, err)
	}
	r, _ = s.Search(ctx, Query{})
	if len(r.Lines) != 1 {
		t.Fatalf("after prune: %+v", r)
	}
}

func TestDailyCap(t *testing.T) {
	ctx := context.Background()
	s, _ := Open(t.TempDir(), 64<<10)
	defer s.Close()
	ts := time.Now().UnixMilli()
	var total, dropped int
	var capped []string
	for i := 0; i < 50; i++ {
		batch := make([]Line, 100)
		for j := range batch {
			batch[j] = Line{ContainerID: 1, TS: ts, Msg: strings.Repeat("x", 100)}
		}
		res, err := s.Append(ctx, batch)
		if err != nil {
			t.Fatal(err)
		}
		total += res.Stored
		dropped += res.Dropped
		capped = append(capped, res.NewlyCapped...)
	}
	if dropped == 0 || total == 0 || len(capped) != 1 {
		t.Fatalf("stored %d dropped %d capped %v", total, dropped, capped)
	}
}

func TestFTSQuery(t *testing.T) {
	if got := FTSQuery(`GET /v1/photos "x"`); got != `"GET"* "v1"* "photos"* "x"*` {
		t.Fatalf("got %s", got)
	}
	if FTSQuery("  ** ") != "" {
		t.Fatal("punctuation only should be empty")
	}
}

// TestSearchBenchmark is the Phase 2 target: a stored search over 7 days and
// 5M lines returns in under a second. It takes a few minutes to build the
// data, so it only runs with MINDON_LOGBENCH=1.
func TestSearchBenchmark(t *testing.T) {
	if os.Getenv("MINDON_LOGBENCH") == "" {
		t.Skip("set MINDON_LOGBENCH=1 to run")
	}
	ctx := context.Background()
	dir := os.Getenv("MINDON_LOGBENCH_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	s, _ := Open(dir, 0)
	defer s.Close()
	const total, days, containers = 5_000_000, 7, 40
	end := time.Now().UTC().Truncate(24 * time.Hour).Add(24*time.Hour - time.Minute)
	start := end.Add(-days * 24 * time.Hour).Add(time.Minute)
	if len(s.Days()) < days {
		words := []string{"GET", "POST", "/v1/photos", "/v1/albums", "200", "404", "ms", "user", "cache", "miss", "hit", "worker", "queue", "job", "thumbnail", "upload", "session", "token", "db", "query", "slow", "connection", "retry"}
		r := rand.New(rand.NewPCG(1, 2))
		step := end.Sub(start) / total
		t0 := time.Now()
		batch := make([]Line, 0, 5000)
		for i := 0; i < total; i++ {
			var b strings.Builder
			for w := 0; w < 8; w++ {
				b.WriteString(words[r.IntN(len(words))])
				b.WriteByte(' ')
			}
			fmt.Fprintf(&b, "id=%d", r.IntN(1_000_000))
			lvl := "info"
			if r.IntN(200) == 0 {
				lvl = "error"
				b.WriteString(" request timeout after 30000ms")
			}
			batch = append(batch, Line{ContainerID: int64(1 + r.IntN(containers)), TS: start.Add(time.Duration(i) * step).UnixMilli(), Level: lvl, Msg: b.String()})
			if len(batch) == cap(batch) {
				if _, err := s.Append(ctx, batch); err != nil {
					t.Fatal(err)
				}
				batch = batch[:0]
			}
		}
		if _, err := s.Append(ctx, batch); err != nil {
			t.Fatal(err)
		}
		t.Logf("inserted %d lines in %s", total, time.Since(t0).Round(time.Second))
	}
	var size int64
	for _, d := range s.Stats() {
		size += d.Bytes
	}
	t.Logf("%d day files, %.0f MB", len(s.Days()), float64(size)/(1<<20))

	from, to := start.UnixMilli(), end.UnixMilli()
	cases := []struct {
		name string
		q    Query
	}{
		{"common word, all containers", Query{Text: "timeout", From: from, To: to}},
		{"rare words, one container", Query{Text: "timeout thumbnail", Containers: []int64{7}, From: from, To: to}},
		{"word + level, one container", Query{Text: "slow query", Containers: []int64{3}, MinLevel: "error", From: from, To: to}},
		{"no match", Query{Text: "nosuchthinganywhere", From: from, To: to}},
		{"level only, one container", Query{Containers: []int64{9}, MinLevel: "error", From: from, To: to}},
		{"latest lines, one container", Query{Containers: []int64{9}, From: from, To: to}},
	}
	for _, c := range cases {
		t0 := time.Now()
		res, err := s.Search(ctx, c.q)
		took := time.Since(t0)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%-30s %4d lines in %s", c.name, len(res.Lines), took.Round(time.Millisecond))
		if took > time.Second {
			t.Errorf("%s took %s, want < 1s", c.name, took)
		}
	}
}

func TestLevelSetsAndStreams(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).UnixMilli()
	lines := []Line{
		{ContainerID: 1, TS: ts, Stream: "out", Level: "trace", Msg: "enter handler"},
		{ContainerID: 1, TS: ts + 1, Stream: "out", Level: "info", Msg: "handler done"},
		{ContainerID: 1, TS: ts + 2, Stream: "err", Level: "error", Msg: "handler failed"},
		{ContainerID: 1, TS: ts + 3, Stream: "err", Level: "fatal", Msg: "handler crashed"},
		{ContainerID: 1, TS: ts + 4, Stream: "out", Level: "", Msg: "handler plain"},
	}
	if _, err := s.Append(ctx, lines); err != nil {
		t.Fatal(err)
	}
	msgs := func(q Query) []string {
		r, err := s.Search(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range r.Lines {
			out = append(out, l.Level+":"+l.Msg)
		}
		return out
	}
	for name, c := range map[string]struct {
		q    Query
		want int
	}{
		"min error includes fatal, not trace": {Query{MinLevel: "error"}, 2},
		"min error with text":                 {Query{MinLevel: "error", Text: "handler"}, 2},
		"set trace and unknown":               {Query{Levels: []string{"trace", ""}}, 2},
		"set with text":                       {Query{Levels: []string{"fatal"}, Text: "handler"}, 1},
		"stderr only":                         {Query{Stream: "err"}, 2},
		"stdout info":                         {Query{Stream: "out", Levels: []string{"info"}}, 1},
	} {
		if got := msgs(c.q); len(got) != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := msgs(Query{Levels: []string{"fatal"}}); len(got) != 1 || got[0] != "fatal:handler crashed" {
		t.Errorf("fatal reads back as %v", got)
	}
}
