package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aljaz-h/mindon/internal/protocol"
	"github.com/aljaz-h/mindon/internal/version"
)

func TestNewerVersion(t *testing.T) {
	if !newer("0.6.0", "0.5.0-dev") || newer("0.5.0", "0.5.0") || newer("0.4.9", "0.5.0") || !newer("0.5.0", "0.5.0-dev") {
		t.Fatal("version compare")
	}
}

func TestSelfUpdate(t *testing.T) {
	old := version.Version
	version.Version = "0.5.0"
	defer func() { version.Version = old }()

	// The "new binary" is a shell script that prints a version.
	bin := []byte("#!/bin/sh\necho mindon-agent 0.6.0\n")
	sum := sha256.Sum256(bin)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(bin) }))
	defer srv.Close()

	dir := t.TempDir()
	exe := filepath.Join(dir, "mindon-agent")
	os.WriteFile(exe, []byte("old"), 0o755)
	exited := make(chan struct{}, 1)
	u := &SelfUpdate{Exe: exe, Prefix: srv.URL + "/", HTTP: srv.Client(), Exit: func() { exited <- struct{}{} }}
	ctrl := NewController(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), false)
	ctrl.EnableSelfUpdate(u)
	if f := ctrl.Features(); len(f) != 1 || f[0] != protocol.FeatureUpdate {
		t.Fatalf("features: %v", f)
	}

	run := func(req protocol.AgentUpdate) protocol.ActionResult {
		got := make(chan protocol.ActionResult, 1)
		ctrl.selfUpdate(context.Background(), req, func(env protocol.Envelope) {
			var r protocol.ActionResult
			env.Decode(&r)
			got <- r
		})
		return <-got
	}
	good := protocol.AgentUpdate{ID: "1", Version: "0.6.0", URL: srv.URL + "/bin", SHA256: hex.EncodeToString(sum[:])}

	bad := good
	bad.URL = "https://evil.example.com/bin"
	if r := run(bad); r.OK || !strings.Contains(r.Error, "official") {
		t.Fatalf("foreign URL: %+v", r)
	}
	bad = good
	bad.Version = "0.4.0"
	if r := run(bad); r.OK || !strings.Contains(r.Error, "not newer") {
		t.Fatalf("downgrade: %+v", r)
	}
	bad = good
	bad.SHA256 = strings.Repeat("00", 32)
	if r := run(bad); r.OK || !strings.Contains(r.Error, "checksum") {
		t.Fatalf("checksum: %+v", r)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatal("binary replaced after a failed update")
	}
	if r := run(good); !r.OK {
		t.Fatalf("update: %+v", r)
	}
	<-exited
	if b, _ := os.ReadFile(exe); string(b) != string(bin) {
		t.Fatal("binary not replaced")
	}

	// Without an updater the agent explains why.
	plain := NewController(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), false)
	got := make(chan protocol.ActionResult, 1)
	plain.selfUpdate(context.Background(), good, func(env protocol.Envelope) { var r protocol.ActionResult; env.Decode(&r); got <- r })
	if r := <-got; r.OK || !strings.Contains(r.Error, "Docker") {
		t.Fatalf("no updater: %+v", r)
	}
}
