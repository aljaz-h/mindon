package store

import (
	"context"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/protocol"
)

func TestDetailSeriesAndRollup(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.EnsureLocalSystem(ctx, "local", "nas"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	base := now.Add(-3 * time.Hour).Truncate(time.Hour)
	// 2 hours of minutes: CPU idle alternates 40/60, a counter grows.
	for i := 0; i < 120; i++ {
		ts := base.Add(time.Duration(i) * time.Minute).UnixMilli()
		idle := 40.0
		if i%2 == 1 {
			idle = 60
		}
		v := map[string]float64{"cpu|idle": idle, "core|0": 10, "net|eth0|rxTotal": float64(1000 + i), "disk|sda|util": 5}
		if err := s.SaveHostDetail(ctx, "local", ts, v); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.DetailSeries(ctx, "local", "cpu|", Ranges["12h"], now)
	if err != nil {
		t.Fatal(err)
	}
	// 12 hours in 5-minute buckets: 2 hours of data is 24 points.
	if len(d.TS) != 24 || len(d.Series) != 1 || d.Series["cpu|idle"] == nil {
		t.Fatalf("12h: %d points, series %v", len(d.TS), keysOf(d.Series))
	}
	if err := s.Rollup(ctx, now); err != nil {
		t.Fatal(err)
	}
	var n int
	var rx float64
	if err := s.R.QueryRow(`SELECT count(*), max(value) FROM metrics_detail_1h WHERE key = 'net|eth0|rxTotal'`).Scan(&n, &rx); err != nil || n != 2 || rx != 1119 {
		t.Fatalf("1h rollup: n=%d max=%v err=%v", n, rx, err)
	}
	var idle float64
	if err := s.R.QueryRow(`SELECT value FROM metrics_detail_1h WHERE key = 'cpu|idle' ORDER BY ts LIMIT 1`).Scan(&idle); err != nil || idle != 50 {
		t.Fatalf("idle avg %v %v", idle, err)
	}
	w, err := s.DetailSeries(ctx, "local", "net|", Ranges["7d"], now)
	if err != nil || len(w.TS) != 2 || *w.Series["net|eth0|rxTotal"][1] != 1119 {
		t.Fatalf("7d: %+v %v", w.TS, err)
	}
	keys, err := s.DetailKeys(ctx, "local", "disk|", now)
	if err != nil || len(keys) != 1 || keys[0] != "disk|sda|util" {
		t.Fatalf("keys %v %v", keys, err)
	}
	// Retention removes old minutes.
	r := DefaultRetention
	r.Minute = time.Hour
	if err := s.Prune(ctx, now, r); err != nil {
		t.Fatal(err)
	}
	if err := s.R.QueryRow(`SELECT count(*) FROM metrics_detail_1m`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after prune %d %v", n, err)
	}
}

func keysOf[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestContainerInstancesTrackRecreation(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.EnsureLocalSystem(ctx, "local", "nas"); err != nil {
		t.Fatal(err)
	}
	sample := func(ts int64, dockerID, image string) int64 {
		ids, err := s.SaveContainerMetrics(ctx, "local", ts, protocol.ContainerMetrics{Containers: []protocol.ContainerStat{{DockerID: dockerID, Name: "web", Image: image, State: "running"}}})
		if err != nil {
			t.Fatal(err)
		}
		return ids["web"]
	}
	id := sample(1000, "aaa", "web:1")
	sample(2000, "aaa", "web:1")
	sample(3000, "bbb", "web:2") // recreated, e.g. by compose after a pull
	list, err := s.ContainerInstances(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].DockerID != "bbb" || !list[0].Current || list[1].DockerID != "aaa" || list[1].Current {
		t.Fatalf("instances %+v", list)
	}
	if list[1].State != StateRemoved || list[1].LastSeen != 3000 || list[1].FirstSeen != 1000 || list[1].Image != "web:1" {
		t.Fatalf("old instance %+v", list[1])
	}
}
