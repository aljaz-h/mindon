package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// raw does a request and decodes any JSON answer into out.
func (h *testHub) raw(t *testing.T, method, path string, body any, out any) int {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.URL+path, rd)
	if body != nil {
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
	data, _ := io.ReadAll(resp.Body)
	if out != nil {
		_ = json.Unmarshal(data, out)
	}
	return resp.StatusCode
}

func TestChannelsAreEncryptedAndMasked(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	var mu sync.Mutex
	var bodies []string
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
	}))
	defer hook.Close()

	secretURL := hook.URL + "/secret-token-123"
	code, out := h.do(t, http.MethodPost, "/api/channels", map[string]any{"name": "Ops hook", "type": "webhook", "config": map[string]any{"url": secretURL}, "isDefault": true})
	if code != http.StatusOK {
		t.Fatalf("create channel: %d %v", code, out)
	}
	id := int64(out["id"].(float64))

	// Stored encrypted.
	ch, _ := h.st.Channel(context.Background(), id)
	if strings.Contains(ch.ConfigEnc, "secret-token") || !strings.HasPrefix(ch.ConfigEnc, "v1:") {
		t.Fatalf("config not encrypted: %s", ch.ConfigEnc)
	}
	// Listed masked.
	var list []map[string]any
	h.raw(t, http.MethodGet, "/api/channels", nil, &list)
	cfg := list[0]["config"].(map[string]any)
	if cfg["url"] != masked {
		t.Fatalf("listed config = %v", cfg)
	}
	// Saving the masked value keeps the secret; the test uses it.
	if code, out := h.do(t, http.MethodPut, "/api/channels/"+itoa(id), map[string]any{"name": "Ops", "type": "webhook", "config": cfg, "isDefault": true}); code != http.StatusOK {
		t.Fatalf("update: %d %v", code, out)
	}
	if code, out := h.do(t, http.MethodPost, "/api/channels/"+itoa(id)+"/test", map[string]any{"name": "Ops", "type": "webhook", "config": cfg}); code != http.StatusOK {
		t.Fatalf("test: %d %v", code, out)
	}
	mu.Lock()
	if len(bodies) != 1 || !strings.Contains(bodies[0], "Mindon test notification") {
		t.Fatalf("hook got %v", bodies)
	}
	mu.Unlock()
	// A failing test reports the reason.
	code, out = h.do(t, http.MethodPost, "/api/channels/test", map[string]any{"name": "x", "type": "slack", "config": map[string]any{"webhookUrl": "http://127.0.0.1:1/x"}})
	if code != http.StatusBadGateway || out["error"] == "" {
		t.Fatalf("failing test: %d %v", code, out)
	}
	if code, _ := h.do(t, http.MethodPost, "/api/channels", map[string]any{"name": "bad", "type": "telegram", "config": map[string]any{}}); code != http.StatusBadRequest {
		t.Fatalf("invalid channel accepted: %d", code)
	}
}

func TestMonitorsAPIAndPush(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") }))
	defer site.Close()

	// Validation.
	code, out := h.do(t, http.MethodPost, "/api/monitors", map[string]any{"name": "x", "type": "http", "intervalSec": 60, "retries": 3, "timeoutSec": 10,
		"config": map[string]any{"url": "not a url"}})
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "URL") {
		t.Fatalf("bad url: %d %v", code, out)
	}
	// "Test" runs one check without saving.
	code, out = h.do(t, http.MethodPost, "/api/monitors/test", map[string]any{"type": "http", "timeoutSec": 5, "config": map[string]any{"url": site.URL, "keyword": "hello"}})
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("test monitor: %d %v", code, out)
	}

	code, out = h.do(t, http.MethodPost, "/api/monitors", map[string]any{"name": "Site", "type": "http", "intervalSec": 20, "retries": 2, "timeoutSec": 5,
		"group": "Web", "tags": []string{"prod"}, "config": map[string]any{"url": site.URL, "authType": "basic", "authUser": "u", "authPass": "p"}})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, out)
	}
	id := int64(out["id"].(float64))
	if out["target"] != site.URL {
		t.Fatalf("target = %v", out["target"])
	}
	waitFor(t, "first check", func() bool {
		m, _ := h.st.Monitor(context.Background(), id)
		return m.Status == store.MonitorUp
	})
	var list []map[string]any
	h.raw(t, http.MethodGet, "/api/monitors", nil, &list)
	if len(list) != 1 || list[0]["status"] != "up" || list[0]["uptime24h"].(float64) != 100 || len(list[0]["recent"].([]any)) == 0 {
		t.Fatalf("list = %v", list)
	}
	var series []map[string]any
	if code := h.raw(t, http.MethodGet, "/api/monitors/"+itoa(id)+"/series?range=24h", nil, &series); code != 200 || len(series) == 0 {
		t.Fatalf("series: %d %v", code, series)
	}

	// Pause stops checks.
	if code, _ := h.do(t, http.MethodPost, "/api/monitors/"+itoa(id)+"/pause", map[string]any{"paused": true}); code != http.StatusNoContent {
		t.Fatalf("pause: %d", code)
	}
	if m, _ := h.st.Monitor(context.Background(), id); m.Status != store.MonitorPaused || m.Enabled {
		t.Fatalf("paused monitor = %+v", m)
	}

	// Push monitor: the URL is the credential.
	code, out = h.do(t, http.MethodPost, "/api/monitors", map[string]any{"name": "Backup", "type": "push", "intervalSec": 3600, "retries": 1, "timeoutSec": 10})
	if code != http.StatusOK || !strings.Contains(out["pushUrl"].(string), "/push/") {
		t.Fatalf("push monitor: %d %v", code, out)
	}
	pushURL := out["pushUrl"].(string)
	pid := int64(out["id"].(float64))
	resp, err := http.Get(h.URL + pushURL[strings.Index(pushURL, "/push/"):] + "?msg=nightly+ok&ping=12")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("push: %v %v", err, resp)
	}
	waitFor(t, "push recorded", func() bool {
		m, _ := h.st.Monitor(context.Background(), pid)
		return m.Status == store.MonitorUp && m.LastMsg == "nightly ok"
	})
	if resp, _ := http.Get(h.URL + "/push/wrong"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown push token: %d", resp.StatusCode)
	}

	// Delete.
	if code, _ := h.do(t, http.MethodDelete, "/api/monitors/"+itoa(id), nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	audit, _ := h.st.Audit(context.Background(), 50, 0)
	if !hasAudit(audit, "monitor.save") || !hasAudit(audit, "monitor.delete") || !hasAudit(audit, "monitor.pause") {
		t.Fatalf("audit = %+v", audit)
	}
}

func hasAudit(list []store.AuditEntry, action string) bool {
	for _, a := range list {
		if a.Action == action {
			return true
		}
	}
	return false
}

func TestMonitorSuggestions(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	ctx := context.Background()
	if err := h.st.CreateSystem(ctx, store.System{ID: "sys1", Name: "box", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	if err := h.in.Hello(ctx, "sys1", protocol.Hello{AgentVersion: "t", ProtocolMajor: 1, SystemInfo: protocol.SystemInfo{IP: "192.168.1.5"}}); err != nil {
		t.Fatal(err)
	}
	env, _ := protocol.New(protocol.TypeMetricsContainers, protocol.ContainerMetrics{Containers: []protocol.ContainerStat{
		{DockerID: "a", Name: "blog", State: "running", Labels: map[string]string{
			"traefik.http.routers.blog.rule": "Host(`blog.example.com`) || Host(`www.example.com`)", "traefik.http.routers.blog.tls.certresolver": "le"}},
		{DockerID: "b", Name: "wiki", State: "running", Labels: map[string]string{"caddy": "wiki.example.com"}},
		{DockerID: "c", Name: "grafana", State: "running", Ports: []string{"3000:3000/tcp"}, Health: "healthy"},
		{DockerID: "d", Name: "postgres", State: "running", Ports: []string{"5432:5432/tcp"}},
		{DockerID: "e", Name: "old", State: "exited", Ports: []string{"8080:80/tcp"}},
	}})
	if err := h.in.Handle(ctx, "sys1", env); err != nil {
		t.Fatal(err)
	}
	var list []suggestion
	h.raw(t, http.MethodGet, "/api/monitors/suggestions", nil, &list)
	got := map[string]suggestion{}
	for _, s := range list {
		got[s.Key] = s
	}
	for _, key := range []string{"http https://blog.example.com", "http https://www.example.com", "http https://wiki.example.com",
		"http http://192.168.1.5:3000", "docker sys1/grafana"} {
		if _, ok := got[key]; !ok {
			t.Errorf("missing suggestion %q in %v", key, list)
		}
	}
	if len(list) != 5 {
		t.Fatalf("got %d suggestions, want 5: %+v", len(list), list)
	}
	if s := got["http https://blog.example.com"]; s.ContainerName != "blog" || s.SystemID != "sys1" || s.Reason != "Traefik rule on blog" {
		t.Fatalf("not pre-linked: %+v", s)
	}
	// Adding one removes it from the list.
	s := got["http https://wiki.example.com"]
	if code, out := h.do(t, http.MethodPost, "/api/monitors", map[string]any{"name": s.Name, "type": s.Type, "config": s.Config, "intervalSec": 60,
		"retries": 3, "timeoutSec": 10, "systemId": s.SystemID, "containerName": s.ContainerName}); code != http.StatusOK {
		t.Fatalf("add suggestion: %d %v", code, out)
	}
	h.raw(t, http.MethodGet, "/api/monitors/suggestions", nil, &list)
	if len(list) != 4 {
		t.Fatalf("after adding: %d suggestions", len(list))
	}
}

func TestStatusPages(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	ctx := context.Background()
	m, err := h.st.SaveMonitor(ctx, store.Monitor{Name: "Website", Type: "push", Config: json.RawMessage(`{}`), IntervalSec: 60, Retries: 1, TimeoutSec: 5, Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	ok, lat := true, 20.0
	_ = h.st.RecordCheck(ctx, m.ID, store.CheckRecord{TS: time.Now().UnixMilli(), OK: ok, LatencyMS: &lat}, store.MonitorState{Status: "up", LastCheckAt: time.Now().UnixMilli()})

	page := map[string]any{"slug": "acme", "title": "Acme status", "published": true, "customDomain": "status.acme.test",
		"groups": []map[string]any{{"name": "Public", "monitors": []int64{m.ID, 999}}}}
	code, out := h.do(t, http.MethodPost, "/api/status-pages", page)
	if code != http.StatusOK {
		t.Fatalf("create page: %d %v", code, out)
	}
	pid := int64(out["id"].(float64))
	if code, _ := h.do(t, http.MethodPost, "/api/status-pages", page); code != http.StatusConflict {
		t.Fatalf("duplicate slug: %d", code)
	}
	if code, out := h.do(t, http.MethodPost, "/api/status-pages/"+itoa(pid)+"/incidents", map[string]any{"title": "Slow logins", "body": "Looking into it"}); code != http.StatusOK {
		t.Fatalf("incident: %d %v", code, out)
	}

	// Public, no session, no targets.
	resp, err := http.Get(h.URL + "/api/public/status/acme")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("public: %v %v", err, resp)
	}
	var pub publicPage
	_ = json.NewDecoder(resp.Body).Decode(&pub)
	resp.Body.Close()
	if pub.Overall != "operational" || len(pub.Groups) != 1 || len(pub.Groups[0].Monitors) != 1 || len(pub.Groups[0].Monitors[0].Bars) != 90 ||
		pub.Groups[0].Monitors[0].Uptime90d == nil || len(pub.Incidents) != 1 {
		t.Fatalf("public page = %+v", pub)
	}
	// Custom domain.
	req, _ := http.NewRequest(http.MethodGet, h.URL+"/api/public/status", nil)
	req.Host = "status.acme.test"
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != 200 {
		t.Fatalf("by domain: %d", resp.StatusCode)
	}
	resp.Body.Close()
	// Unpublished pages are hidden from the public.
	page["published"] = false
	h.do(t, http.MethodPut, "/api/status-pages/"+itoa(pid), page)
	if resp, _ := http.Get(h.URL + "/api/public/status/acme"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unpublished page served: %d", resp.StatusCode)
	}
	if code := h.raw(t, http.MethodGet, "/api/public/status/acme", nil, nil); code != 200 {
		t.Fatalf("signed-in preview of unpublished page: %d", code)
	}
}
