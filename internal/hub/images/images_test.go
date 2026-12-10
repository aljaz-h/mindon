package images

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/registry"
	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

type fakeLookup struct {
	mu       sync.Mutex
	digests  map[string]string // short ref -> digest
	versions map[string]string // digest -> version
	digestN  int
	versionN int
}

func (f *fakeLookup) Digest(_ context.Context, r registry.Ref) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.digestN++
	if d, ok := f.digests[r.Short()]; ok {
		return d, nil
	}
	return "", &registry.Error{Status: 404, Msg: r.Short() + " not found"}
}

func (f *fakeLookup) Version(_ context.Context, _ registry.Ref, digest, arch string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.versionN++
	if arch != "amd64" {
		return "", errors.New("unexpected arch " + arch)
	}
	return f.versions[digest], nil
}

type sink struct {
	mu   sync.Mutex
	msgs []notify.Message
}

func (s *sink) Dispatch(_ context.Context, _ []int64, _ int64, m notify.Message) {
	s.mu.Lock()
	s.msgs = append(s.msgs, m)
	s.mu.Unlock()
}
func (s *sink) DefaultChannels(context.Context) []int64 { return []int64{1} }

func setup(t *testing.T) (*Service, *store.Store, *fakeLookup, *sink) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.EnsureLocalSystem(ctx, "local", "nas"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateSystemInfo(ctx, "local", protocol.Hello{SystemInfo: protocol.SystemInfo{Arch: "amd64"}}); err != nil {
		t.Fatal(err)
	}
	box, _ := secretbox.New([]byte(strings.Repeat("k", 32)))
	n := &sink{}
	svc := New(st, box, nil, n, slog.New(slog.NewTextHandler(io.Discard, nil)))
	f := &fakeLookup{digests: map[string]string{}, versions: map[string]string{}}
	svc.Lookup = f
	return svc, st, f, n
}

func report(t *testing.T, st *store.Store, cts ...protocol.ContainerStat) {
	t.Helper()
	if _, err := st.SaveContainerMetrics(context.Background(), "local", 1, protocol.ContainerMetrics{Containers: cts}); err != nil {
		t.Fatal(err)
	}
}

func web(digest, version string) protocol.ContainerStat {
	return protocol.ContainerStat{DockerID: "d1", Name: "web", Image: "nginx:1.27", State: "running", ImageRef: "nginx:1.27",
		ImageID: "sha256:img-" + digest, RepoDigests: []string{"nginx@" + digest}, ImageVersion: version}
}

func statusOf(t *testing.T, svc *Service, name string) Status {
	t.Helper()
	list, err := svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no status for %s in %+v", name, list)
	return Status{}
}

// The phase's "done when": an outdated container is flagged within one
// check, one notification is sent for that digest (none on re-check), and
// updating it clears the flag.
func TestUpdateFlaggedOnceAndCleared(t *testing.T) {
	svc, st, f, n := setup(t)
	ctx := context.Background()
	report(t, st, web("sha256:old", "1.27.3"))
	f.digests["nginx:1.27"] = "sha256:new"
	f.versions["sha256:new"] = "1.27.4"

	if got := statusOf(t, svc, "web").Status; got != StatusUnchecked {
		t.Fatalf("before the first check: %s", got)
	}
	svc.CheckAll(ctx)
	s := statusOf(t, svc, "web")
	if s.Status != StatusUpdate || s.LocalVersion != "1.27.3" || s.RemoteVersion != "1.27.4" || s.RemoteDigest != "sha256:new" {
		t.Fatalf("after check: %+v", s)
	}
	if len(n.msgs) != 1 || n.msgs[0].Kind != "update" || !strings.Contains(n.msgs[0].Body, "nginx:1.27 (1.27.3 → 1.27.4) for web on nas") {
		t.Fatalf("messages: %+v", n.msgs)
	}

	svc.CheckAll(ctx)
	svc.CheckAll(ctx)
	if len(n.msgs) != 1 || f.versionN != 1 {
		t.Fatalf("re-checks sent %d messages and %d version lookups", len(n.msgs), f.versionN)
	}

	report(t, st, web("sha256:new", "1.27.4"))
	if s := statusOf(t, svc, "web"); s.Status != StatusCurrent {
		t.Fatalf("after updating: %+v", s)
	}

	// A later release is a new digest: announced once more.
	f.digests["nginx:1.27"] = "sha256:newer"
	svc.CheckAll(ctx)
	if len(n.msgs) != 2 {
		t.Fatalf("new digest: %d messages", len(n.msgs))
	}
}

func TestOneLookupPerImageAndStatuses(t *testing.T) {
	svc, st, f, n := setup(t)
	ctx := context.Background()
	a := web("sha256:old", "")
	b := web("sha256:old", "")
	b.Name, b.DockerID = "web2", "d2"
	pinned := protocol.ContainerStat{DockerID: "d3", Name: "db", State: "running", ImageRef: "postgres@sha256:abc", ImageID: "sha256:p", RepoDigests: []string{"postgres@sha256:abc"}}
	local := protocol.ContainerStat{DockerID: "d4", Name: "mine", State: "running", ImageRef: "myapp:dev", ImageID: "sha256:m"}
	ignored := web("sha256:old", "")
	ignored.Name, ignored.DockerID, ignored.Labels = "quiet", "d5", map[string]string{IgnoreLabel: "false"}
	old := protocol.ContainerStat{DockerID: "d6", Name: "legacy", State: "running", Image: "redis"}
	missing := web("sha256:x", "")
	missing.Name, missing.DockerID, missing.ImageRef, missing.RepoDigests = "gone", "d7", "ghcr.io/o/gone:1", []string{"ghcr.io/o/gone@sha256:x"}
	report(t, st, a, b, pinned, local, ignored, old, missing)
	f.digests["nginx:1.27"] = "sha256:new"

	if checked := svc.CheckAll(ctx); checked != 2 || f.digestN != 2 {
		t.Fatalf("checked %d refs with %d lookups, want 2 (nginx once, ghcr once)", checked, f.digestN)
	}
	want := map[string]string{"web": StatusUpdate, "web2": StatusUpdate, "db": StatusPinned, "mine": StatusLocal,
		"quiet": StatusIgnored, "legacy": StatusUnknown, "gone": StatusError}
	for name, w := range want {
		if s := statusOf(t, svc, name); s.Status != w {
			t.Errorf("%s: %s, want %s (%+v)", name, s.Status, w, s)
		}
	}
	if s := statusOf(t, svc, "gone"); !strings.Contains(s.Error, "not found") {
		t.Errorf("error not kept: %+v", s)
	}
	if len(n.msgs) != 1 || n.msgs[0].Title != "2 image updates available" {
		t.Fatalf("messages %+v", n.msgs)
	}
	list, _ := svc.List(ctx)
	if list[0].Status != StatusUpdate || list[2].Status != StatusError {
		t.Errorf("order: %+v", list)
	}

	// A registry outage keeps the known update visible.
	delete(f.digests, "nginx:1.27")
	svc.CheckAll(ctx)
	if s := statusOf(t, svc, "web"); s.Status != StatusUpdate || s.Error == "" {
		t.Fatalf("after a failed re-check: %+v", s)
	}
}

func TestRegistryCredentialsSealed(t *testing.T) {
	svc, st, _, _ := setup(t)
	ctx := context.Background()
	sealed, err := svc.SealSecret("hunter2")
	if err != nil || sealed == "" || strings.Contains(sealed, "hunter2") {
		t.Fatalf("sealed %q %v", sealed, err)
	}
	if _, err := st.SaveRegistry(ctx, store.Registry{Host: "ghcr.io", Username: "me", Secret: sealed}); err != nil {
		t.Fatal(err)
	}
	if u, p := svc.credentials("ghcr.io"); u != "me" || p != "hunter2" {
		t.Fatalf("credentials %q %q", u, p)
	}
	if u, p := svc.credentials("docker.io"); u != "" || p != "" {
		t.Fatalf("unknown host gave %q %q", u, p)
	}
}
