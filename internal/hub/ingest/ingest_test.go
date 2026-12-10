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
