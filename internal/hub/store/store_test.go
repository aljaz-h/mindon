package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/protocol"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "mindon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestMigrateIsIdempotent(t *testing.T) {
	s := openTest(t)
	if err := s.migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestFirstAdminOnlyOnce(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, err := s.CreateFirstAdmin(ctx, "a@example.com", "a@example.com", "A", "h"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateFirstAdmin(ctx, "b@example.com", "b@example.com", "B", "h"); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second admin: got %v, want ErrSetupDone", err)
	}
	u, err := s.UserByEmail(ctx, "A@EXAMPLE.com")
	if err != nil || u.Role != "admin" {
		t.Fatalf("lookup: %+v %v", u, err)
	}
}

func TestEnrollmentSingleUse(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	exp := time.Now().Add(time.Hour).UnixMilli()
	if err := s.CreateEnrollment(ctx, System{ID: "sys1", Name: "media-box"}, "tok", 0, exp); err != nil {
		t.Fatal(err)
	}
	id, err := s.RedeemEnrollment(ctx, "tok", "key")
	if err != nil || id != "sys1" {
		t.Fatalf("redeem: %q %v", id, err)
	}
	if _, err := s.RedeemEnrollment(ctx, "tok", "key2"); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("second redeem: %v", err)
	}
	if got, err := s.SystemByKey(ctx, "key"); err != nil || got != "sys1" {
		t.Fatalf("by key: %q %v", got, err)
	}
	// Expired tokens are refused and pruned with their pending system.
	if err := s.CreateEnrollment(ctx, System{ID: "sys2", Name: "old"}, "tok2", 0, time.Now().Add(-time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RedeemEnrollment(ctx, "tok2", "k"); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("expired redeem: %v", err)
	}
	if err := s.Prune(ctx, time.Now(), DefaultRetention); err != nil {
		t.Fatal(err)
	}
	if _, err := s.System(ctx, "sys2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired pending system should be pruned, got %v", err)
	}
}

func TestRollupAndSeries(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.EnsureLocalSystem(ctx, "local", "nas"); err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-3 * time.Hour).Truncate(time.Hour)
	// One sample every 10s for 2 hours; CPU alternates 10/30 so avg=20, max=30.
	for i := 0; i < 720; i++ {
		ts := base.Add(time.Duration(i) * 10 * time.Second).UnixMilli()
		cpu := 10.0
		if i%2 == 1 {
			cpu = 30
		}
		m := protocol.HostMetrics{CPU: cpu, MemUsed: 100, MemTotal: 200, MemCache: 40, Disks: []protocol.DiskUsage{{Device: "sda", Mount: "/", Total: 10, Used: 5}}}
		if err := s.SaveHostMetrics(ctx, "local", ts, m); err != nil {
			t.Fatal(err)
		}
		cm := protocol.ContainerMetrics{Containers: []protocol.ContainerStat{{DockerID: "x", Name: "api", State: "running", CPU: cpu, Mem: 50}}}
		if _, err := s.SaveContainerMetrics(ctx, "local", ts, cm); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Rollup(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Running twice must not change anything.
	if err := s.Rollup(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	var n int
	var avg, mx float64
	if err := s.R.QueryRow(`SELECT count(*), avg(cpu), max(cpu_max) FROM metrics_host_1m`).Scan(&n, &avg, &mx); err != nil {
		t.Fatal(err)
	}
	if n != 120 || avg != 20 || mx != 30 {
		t.Fatalf("1m rollup: n=%d avg=%v max=%v", n, avg, mx)
	}
	if err := s.R.QueryRow(`SELECT count(*), max(cpu_max) FROM metrics_host_1h`).Scan(&n, &mx); err != nil {
		t.Fatal(err)
	}
	if n != 2 || mx != 30 {
		t.Fatalf("1h rollup: n=%d max=%v", n, mx)
	}
	if err := s.R.QueryRow(`SELECT count(*) FROM metrics_container_1h`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("container 1h rollup: n=%d err=%v", n, err)
	}

	for name, want := range map[string]int{"24h": 60, "7d": 12, "30d": 2} {
		series, err := s.HostSeries(ctx, "local", Ranges[name], time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(series.TS) != want {
			t.Errorf("%s: %d points, want %d", name, len(series.TS), want)
		}
		if len(series.MemCache) != len(series.TS) || series.MemCache[0] != 40 {
			t.Errorf("%s: memCache %v", name, series.MemCache[:min(3, len(series.MemCache))])
		}
	}

	// All containers of the server on one time axis, each bucket filled.
	for name, wantPts := range map[string]int{"24h": 24, "7d": 2} {
		cs, err := s.SystemContainerSeries(ctx, "local", Ranges[name], time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(cs.TS) != wantPts || len(cs.Containers) != 1 || cs.Containers[0].Name != "api" {
			t.Fatalf("%s: %d points, containers %+v", name, len(cs.TS), cs.Containers)
		}
		c := cs.Containers[0]
		if len(c.CPU) != len(cs.TS) || c.CPU[0] == nil || *c.CPU[0] != 20 || *c.Mem[0] != 50 {
			t.Fatalf("%s: first point cpu=%v mem=%v", name, c.CPU[0], c.Mem[0])
		}
	}

	// Retention drops raw rows older than 1h when configured so.
	r := DefaultRetention
	r.Raw = time.Hour
	if err := s.Prune(ctx, time.Now(), r); err != nil {
		t.Fatal(err)
	}
	if err := s.R.QueryRow(`SELECT count(*) FROM metrics_host_raw`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("raw after prune: %d %v", n, err)
	}
}

func TestContainersMarkedRemoved(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	_ = s.EnsureLocalSystem(ctx, "local", "nas")
	two := protocol.ContainerMetrics{Containers: []protocol.ContainerStat{{Name: "a", State: "running"}, {Name: "b", State: "exited"}}}
	if _, err := s.SaveContainerMetrics(ctx, "local", 1000, two); err != nil {
		t.Fatal(err)
	}
	one := protocol.ContainerMetrics{Containers: []protocol.ContainerStat{{Name: "a", State: "running"}}}
	if _, err := s.SaveContainerMetrics(ctx, "local", 2000, one); err != nil {
		t.Fatal(err)
	}
	list, err := s.Containers(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "a" {
		t.Fatalf("got %+v", list)
	}
}
