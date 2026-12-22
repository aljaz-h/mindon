package ingest

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// A host without containers must serialise as [], never null: the UI relies on it.
func TestSnapshotEmptyContainersIsArray(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = st.EnsureLocalSystem(context.Background(), "local", "x")
	s := New(st, live.NewBroker(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	env, _ := protocol.New(protocol.TypeMetricsContainers, protocol.ContainerMetrics{Containers: []protocol.ContainerStat{}})
	if err := s.Handle(context.Background(), "local", env); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"local", "unknown"} {
		b, _ := json.Marshal(s.Snapshot(id))
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if _, ok := m["containers"].([]any); !ok {
			t.Errorf("%s: containers = %v, want []", id, m["containers"])
		}
	}
}

func TestImageUpdatedEvent(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = st.EnsureLocalSystem(ctx, "local", "x")
	s := New(st, live.NewBroker(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	sample := func(id, version string) {
		ct := protocol.ContainerStat{DockerID: "d-" + id, Name: "web", Image: "nginx:1.27", State: "running",
			ImageRef: "nginx:1.27", ImageID: id, ImageVersion: version, RepoDigests: []string{"nginx@sha256:" + id}}
		env, _ := protocol.New(protocol.TypeMetricsContainers, protocol.ContainerMetrics{Containers: []protocol.ContainerStat{ct}})
		if err := s.Handle(ctx, "local", env); err != nil {
			t.Fatal(err)
		}
	}
	updates := func() []store.Event {
		ev, _ := st.Events(ctx, store.EventFilter{Kind: "container.image_updated"}, 10)
		return ev
	}
	sample("sha256:aaa", "1.27.3")
	sample("sha256:aaa", "1.27.3")
	if n := len(updates()); n != 0 {
		t.Fatalf("%d update events without a change", n)
	}
	sample("sha256:bbb", "1.27.4")
	ev := updates()
	if len(ev) != 1 || ev[0].Text != "Container web updated: 1.27.3 → 1.27.4" || ev[0].ContainerID == 0 {
		t.Fatalf("events %+v", ev)
	}
	// After a hub restart the first sample is compared with the database.
	s = New(st, live.NewBroker(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	sample("sha256:bbb", "1.27.4")
	sample("sha256:ccc", "")
	ev = updates()
	if len(ev) != 2 || ev[0].Text != "Container web updated to a new nginx:1.27 image" {
		t.Fatalf("after restart %+v", ev)
	}
}

func TestPausedServerDropsSamples(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = st.EnsureLocalSystem(ctx, "local", "x")
	on := true
	if err := st.UpdateSystemSettings(ctx, "local", store.SystemSettings{Paused: &on}); err != nil {
		t.Fatal(err)
	}
	s := New(st, live.NewBroker(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := s.LoadPaused(ctx); err != nil {
		t.Fatal(err)
	}
	send := func() {
		env, _ := protocol.New(protocol.TypeMetricsHost, protocol.HostMetrics{CPU: 50, MemTotal: 100})
		if err := s.Handle(ctx, "local", env); err != nil {
			t.Fatal(err)
		}
	}
	count := func() (n int) {
		_ = st.R.QueryRow(`SELECT count(*) FROM metrics_host_raw`).Scan(&n)
		return n
	}
	send()
	if count() != 0 || s.Snapshot("local").Host != nil {
		t.Fatal("a paused server's sample was kept")
	}
	s.SetPaused("local", false)
	send()
	if count() != 1 || s.Snapshot("local").Host == nil {
		t.Fatal("an unpaused server's sample was dropped")
	}
	s.SetPaused("local", true)
	if s.Snapshot("local").Host != nil {
		t.Fatal("pausing kept the stale live view")
	}
}

func TestContainerCPUIsShareOfServer(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = st.EnsureLocalSystem(ctx, "local", "x")
	send := func(s *Service) float64 {
		env, _ := protocol.New(protocol.TypeMetricsContainers, protocol.ContainerMetrics{Containers: []protocol.ContainerStat{{DockerID: "a", Name: "mq", State: "running", CPU: 200}}})
		if err := s.Handle(ctx, "local", env); err != nil {
			t.Fatal(err)
		}
		return s.Snapshot("local").Containers[0].CPU
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(st, live.NewBroker(), log)
	if err := s.Hello(ctx, "local", protocol.Hello{SystemInfo: protocol.SystemInfo{Cores: 8}}); err != nil {
		t.Fatal(err)
	}
	// Two full cores of eight are a quarter of the server.
	if got := send(s); got != 25 {
		t.Fatalf("live CPU %v, want 25", got)
	}
	var stored float64
	if err := st.R.QueryRow(`SELECT cpu FROM metrics_container_raw`).Scan(&stored); err != nil || stored != 25 {
		t.Fatalf("stored CPU %v %v", stored, err)
	}
	// Without a hello since the hub started, the stored core count is used.
	if got := send(New(st, live.NewBroker(), log)); got != 25 {
		t.Fatalf("CPU from stored cores %v, want 25", got)
	}
}
