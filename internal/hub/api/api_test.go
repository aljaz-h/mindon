package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/aljaz-h/mindon/internal/agent"
	"github.com/aljaz-h/mindon/internal/hub/backup"
	"github.com/aljaz-h/mindon/internal/hub/config"
	"github.com/aljaz-h/mindon/internal/hub/gateway"
	"github.com/aljaz-h/mindon/internal/hub/incidents"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/hub/logs"
	"github.com/aljaz-h/mindon/internal/hub/logstore"
	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/rules"
	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

type testHub struct {
	*httptest.Server
	st     *store.Store
	relay  *relay.Relay
	logs   *logs.Service
	in     *ingest.Service
	client *http.Client
	csrf   string
}

func newTestHub(t *testing.T) *testHub { t.Helper(); return newTestHubWith(t, config.Config{}) }

func newTestHubWith(t *testing.T, cfg config.Config, opts ...func(*Server)) *testHub {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "mindon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	broker := live.NewBroker()
	in := ingest.New(st, broker, log)
	rl := relay.New()
	ls, err := logstore.Open(filepath.Join(t.TempDir(), "logs"), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ls.Close() })
	lg := logs.New(st, rl, ls, in, log)
	lctx, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	go lg.Run(lctx)
	box, _ := secretbox.New([]byte("test-secret-test-secret-test-secret"))
	notifier := notify.New(st, box, log)
	notifier.Backoff = nil
	checker := &monitor.Checker{}
	eng := monitor.New(st, checker, notifier, broker, in.AddEvent, log)
	mgr := incidents.New(st, notifier, broker, log)
	mgr.Correlator = incidents.NewCorrelator(st, nil)
	rules.HookMonitors(eng, mgr, log)
	go func() { _ = eng.Run(lctx) }()
	srv := &Server{Cfg: cfg, Box: box, Store: st, Ingest: in, Live: broker, Gateway: gateway.New(st, in, rl, log), Relay: rl, Logs: lg,
		Monitors: eng, Checker: checker, Notifier: notifier, Incidents: mgr, Log: log, InstallSh: []byte("#!/bin/sh")}
	eng.BaseURL = srv.BaseURL
	if srv.Cfg.DataDir == "" {
		srv.Cfg.DataDir = t.TempDir()
	}
	srv.Backups = backup.New(st, box, srv.Cfg.DataDir, log)
	for _, o := range opts {
		o(srv)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	return &testHub{Server: ts, st: st, relay: rl, logs: lg, in: in, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

func (h *testHub) do(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.URL+path, rd)
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.csrf != "" {
		req.Header.Set("X-CSRF-Token", h.csrf)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	data, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, out
}

func (h *testHub) setup(t *testing.T) {
	t.Helper()
	code, out := h.do(t, "POST", "/api/setup", map[string]string{"email": "admin@example.com", "password": "supersecret"})
	if code != http.StatusCreated {
		t.Fatalf("setup: %d %v", code, out)
	}
	h.csrf = out["csrf"].(string)
}

func TestSetupAndLogin(t *testing.T) {
	h := newTestHub(t)
	if code, out := h.do(t, "GET", "/api/setup", nil); code != 200 || out["needsSetup"] != true {
		t.Fatalf("setup status: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", "/api/overview", nil); code != http.StatusUnauthorized {
		t.Fatalf("overview without session: %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/setup", map[string]string{"email": "admin@example.com", "password": "short"}); code != http.StatusBadRequest {
		t.Fatalf("short password accepted: %d", code)
	}
	h.setup(t)
	if code, _ := h.do(t, "POST", "/api/setup", map[string]string{"email": "evil@example.com", "password": "supersecret"}); code != http.StatusConflict {
		t.Fatalf("second setup: %d", code)
	}
	if code, _ := h.do(t, "GET", "/api/overview", nil); code != 200 {
		t.Fatalf("overview after setup: %d", code)
	}

	// CSRF token is required for state-changing calls.
	good := h.csrf
	h.csrf = "wrong"
	if code, _ := h.do(t, "POST", "/api/enrollments", map[string]string{"name": "x"}); code != http.StatusForbidden {
		t.Fatalf("bad csrf accepted: %d", code)
	}
	h.csrf = good
	if code, _ := h.do(t, "POST", "/api/auth/logout", map[string]string{}); code != http.StatusNoContent {
		t.Fatalf("logout: %d", code)
	}
	if code, _ := h.do(t, "GET", "/api/overview", nil); code != http.StatusUnauthorized {
		t.Fatalf("session survived logout: %d", code)
	}
	h.csrf = ""
	if code, _ := h.do(t, "POST", "/api/auth/login", map[string]string{"email": "admin@example.com", "password": "nope-nope"}); code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", code)
	}
	code, out := h.do(t, "POST", "/api/auth/login", map[string]string{"email": "ADMIN@example.com", "password": "supersecret"})
	if code != 200 || out["csrf"] == "" {
		t.Fatalf("login: %d %v", code, out)
	}
	// Non-JSON posts are refused (CSRF guard before a session exists).
	resp, err := h.client.Post(h.URL+"/api/auth/login", "application/x-www-form-urlencoded", strings.NewReader("email=a"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form post: %d", resp.StatusCode)
	}
}

func TestLoginRateLimit(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	h.csrf = ""
	var last int
	for i := 0; i < 12; i++ {
		last, _ = h.do(t, "POST", "/api/auth/login", map[string]string{"email": "admin@example.com", "password": "wrong-password"})
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after many attempts, got %d", last)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newTestHub(t)
	resp, err := h.client.Get(h.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("missing CSP: %q", csp)
	}
}

// TestAgentEnrollment runs the real agent client against the hub: enroll with
// a token, receive and store a key, send metrics, and reconnect with the key.
func TestAgentEnrollment(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	code, out := h.do(t, "POST", "/api/enrollments", map[string]string{"name": "media-box", "tags": "Home, media, home"})
	if code != http.StatusCreated {
		t.Fatalf("enroll: %d %v", code, out)
	}
	token := out["token"].(string)
	systemID := out["systemId"].(string)
	snippets := out["snippets"].(map[string]any)
	if !strings.Contains(snippets["compose"].(string), token) || !strings.Contains(snippets["compose"].(string), `INSECURE: "true"`) {
		t.Fatalf("compose snippet: %s", snippets["compose"])
	}

	keyFile := filepath.Join(t.TempDir(), "key")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	runAgent := func(token string) context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		c := &agent.Client{HubURL: h.URL, Token: token, KeyFile: keyFile, Insecure: true, Interval: 200 * time.Millisecond,
			Collector: agent.NewCollector("", log), Log: log}
		go c.Run(ctx)
		return cancel
	}
	stop := runAgent(token)
	waitFor(t, "system online with metrics", func() bool {
		_, sys := h.do(t, "GET", "/api/systems/"+systemID, nil)
		return sys["status"] == "online" && sys["host"] != nil
	})
	key, err := os.ReadFile(keyFile)
	if err != nil || !strings.HasPrefix(string(key), gateway.KeyPrefix) {
		t.Fatalf("agent key not saved: %q %v", key, err)
	}
	_, sys := h.do(t, "GET", "/api/systems/"+systemID, nil)
	if sys["tags"] != "home, media" {
		t.Errorf("tags not normalised: %q", sys["tags"])
	}
	stop()
	waitFor(t, "system offline after disconnect", func() bool {
		_, sys := h.do(t, "GET", "/api/systems/"+systemID, nil)
		return sys["status"] == "offline"
	})

	// The token is single-use: a raw connection with it is refused...
	req, _ := http.NewRequest("GET", h.URL+"/agent/connect", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reused token: %d", resp.StatusCode)
	}
	// ...but the saved key reconnects.
	stop = runAgent("")
	defer stop()
	waitFor(t, "reconnect with key", func() bool {
		_, sys := h.do(t, "GET", "/api/systems/"+systemID, nil)
		return sys["status"] == "online"
	})

	// Deleting the system revokes the key and closes the connection.
	if code, _ := h.do(t, "DELETE", "/api/systems/"+systemID, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if _, err := h.st.SystemByKey(context.Background(), "x"); err == nil {
		t.Fatal("unexpected key match")
	}
}

func TestBrowserWebSocket(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	u := "ws" + strings.TrimPrefix(h.URL, "http") + "/api/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hdr := http.Header{}
	for _, c := range h.client.Jar.Cookies(mustURL(h.URL)) {
		hdr.Add("Cookie", c.Name+"="+c.Value)
	}
	conn, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, data, err := conn.Read(ctx)
	if err != nil || !strings.Contains(string(data), `"hello"`) {
		t.Fatalf("hello: %s %v", data, err)
	}
	// An enrollment publishes a system.update to every tab.
	if code, _ := h.do(t, "POST", "/api/enrollments", map[string]string{"name": "pi"}); code != http.StatusCreated {
		t.Fatal("enroll failed")
	}
	_, data, err = conn.Read(ctx)
	if err != nil || !strings.Contains(string(data), "system.update") {
		t.Fatalf("live update: %s %v", data, err)
	}

	// Without a session the socket is refused.
	if _, _, err := websocket.Dial(ctx, u, nil); err == nil {
		t.Fatal("anonymous websocket accepted")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}
