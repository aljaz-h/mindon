package dockerapi

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"
)

// fakeDocker serves canned responses on a unix socket.
func fakeDocker(t *testing.T, routes map[string]any) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for path, body := range routes {
		body := body
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(body)
		})
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock
}

func TestContainersAndStats(t *testing.T) {
	sock := fakeDocker(t, map[string]any{
		"/containers/json": []map[string]any{{"Id": "abc123", "Names": []string{"/api"}, "Image": "api:1", "State": "running", "Status": "Up 2 hours (healthy)"}},
		"/containers/abc123/stats": map[string]any{
			"memory_stats": map[string]any{"usage": 1000, "limit": 4000, "stats": map[string]any{"inactive_file": 200}},
			"networks":     map[string]any{"eth0": map[string]any{"rx_bytes": 10, "tx_bytes": 5}, "eth1": map[string]any{"rx_bytes": 1, "tx_bytes": 1}},
			"blkio_stats":  map[string]any{"io_service_bytes_recursive": []map[string]any{{"op": "read", "value": 7}, {"op": "Write", "value": 3}}},
		},
	})
	if !SocketAvailable(sock) {
		t.Fatal("socket should be available")
	}
	c := New(sock)
	ctx := context.Background()
	list, err := c.Containers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name() != "api" {
		t.Fatalf("unexpected list %+v", list)
	}
	st, err := c.Stats(ctx, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if st.MemUsed() != 800 {
		t.Errorf("mem used = %d, want 800", st.MemUsed())
	}
	if rx, tx := st.NetTotals(); rx != 11 || tx != 6 {
		t.Errorf("net = %d/%d", rx, tx)
	}
	if r, w := st.BlkTotals(); r != 7 || w != 3 {
		t.Errorf("blk = %d/%d", r, w)
	}
}
