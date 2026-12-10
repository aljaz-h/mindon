package agent

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/aljaz-h/mindon/internal/dockerapi"
)

// TestDockerIntegration runs against the real Docker socket when one is
// available (CI has one) and is skipped otherwise.
func TestDockerIntegration(t *testing.T) {
	if !dockerapi.SocketAvailable(dockerapi.DefaultSocket) {
		t.Skip("no Docker socket")
	}
	c := NewCollector(dockerapi.DefaultSocket, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := context.Background()
	if _, err := c.docker.Info(ctx); err != nil {
		t.Skipf("docker not reachable: %v", err)
	}
	first, err := c.collectContainers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.collectContainers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Containers) != len(second.Containers) {
		t.Logf("container count changed between samples: %d -> %d", len(first.Containers), len(second.Containers))
	}
	for _, ct := range second.Containers {
		if ct.Name == "" || ct.State == "" {
			t.Errorf("incomplete container %+v", ct)
		}
		if ct.State == "running" && ct.MemLimit == 0 {
			t.Errorf("running container %s has no memory limit reported", ct.Name)
		}
	}
	if info := c.SystemInfo(ctx); !info.HasDocker {
		t.Error("expected HasDocker")
	}
}
