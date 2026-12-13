package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/backup"
	"github.com/aljaz-h/mindon/internal/hub/config"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

func get(t *testing.T, url, bearer string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

// seedMonitor adds an up HTTP monitor with one successful check.
func seedMonitor(t *testing.T, st *store.Store, name string, status string) store.Monitor {
	t.Helper()
	ctx := context.Background()
	m, err := st.SaveMonitor(ctx, store.Monitor{Name: name, Type: "http", Config: json.RawMessage(`{"url":"https://example.com"}`), IntervalSec: 3600, Retries: 1, TimeoutSec: 10, Group: "web"})
	if err != nil {
		t.Fatal(err)
	}
	lat := 42.0
	now := time.Now().UnixMilli()
	if err := st.RecordCheck(ctx, m.ID, store.CheckRecord{TS: now, OK: status == store.MonitorUp, LatencyMS: &lat}, store.MonitorState{Status: status, LastCheckAt: now, LastChangeAt: now, LastLatencyMS: &lat}); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPrometheusMetrics(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	seedMonitor(t, h.st, `web "main"`, store.MonitorUp)
	if code, _, hdr := get(t, h.URL+"/metrics", ""); code != http.StatusUnauthorized || hdr.Get("WWW-Authenticate") == "" {
		t.Fatalf("metrics without key: %d", code)
	}
	_, out := h.do(t, "POST", "/api/api-keys", map[string]any{"name": "prometheus", "role": "viewer"})
	key := out["token"].(string)
	code, body, hdr := get(t, h.URL+"/metrics", key)
	if code != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Fatalf("metrics: %d %s", code, hdr.Get("Content-Type"))
	}
	for _, want := range []string{
		"# TYPE mindon_monitor_up gauge",
		`mindon_monitor_up{monitor="1",name="web \"main\"",type="http",group="web"} 1`,
		`mindon_monitor_latency_seconds{monitor="1",name="web \"main\"",type="http",group="web"} 0.042`,
		`mindon_monitor_status{monitor="1",name="web \"main\"",type="http",group="web",status="up"} 1`,
		`mindon_incidents_open{severity="critical"} 0`,
		"mindon_build_info{version=",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
	// Each family's HELP/TYPE appears once.
	if strings.Count(body, "# TYPE mindon_monitor_status ") != 1 {
		t.Fatal("TYPE repeated")
	}
}

func TestMetricsPublic(t *testing.T) {
	h := newTestHubWith(t, config.Config{MetricsPublic: true})
	if code, _, _ := get(t, h.URL+"/metrics", ""); code != 200 {
		t.Fatalf("public metrics: %d", code)
	}
}

func TestStatusBadges(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	up := seedMonitor(t, h.st, "API", store.MonitorUp)
	hidden := seedMonitor(t, h.st, "Secret admin", store.MonitorDown)
	p, err := h.st.SaveStatusPage(context.Background(), store.StatusPage{Slug: "acme", Title: "Acme", Theme: "dark", Published: true, Groups: []store.StatusGroup{{Name: "x", Monitors: []int64{up.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	code, svg, hdr := get(t, h.URL+"/api/public/badge/acme/1", "")
	if code != 200 || hdr.Get("Content-Type") != "image/svg+xml; charset=utf-8" || !strings.Contains(svg, ">API</text>") || !strings.Contains(svg, ">up</text>") {
		t.Fatalf("status badge: %d %s", code, svg)
	}
	if hdr.Get("X-Frame-Options") != "" {
		t.Fatal("badge not embeddable")
	}
	if _, svg, _ := get(t, h.URL+"/api/public/badge/acme/1.svg?type=uptime", ""); !strings.Contains(svg, "uptime 30d") || !strings.Contains(svg, "100.00%") {
		t.Fatalf("uptime badge: %s", svg)
	}
	if _, svg, _ := get(t, h.URL+"/api/public/badge/acme/1?type=latency&label=%3Cb%3E", ""); !strings.Contains(svg, "42 ms") || strings.Contains(svg, "<b>") {
		t.Fatalf("latency badge: %s", svg)
	}
	if _, svg, _ := get(t, h.URL+"/api/public/badge/acme", ""); !strings.Contains(svg, ">Acme</text>") || !strings.Contains(svg, "operational") {
		t.Fatalf("page badge: %s", svg)
	}
	// A monitor that is not on the page has no badge.
	if _, svg, _ := get(t, h.URL+"/api/public/badge/acme/"+strconv.FormatInt(hidden.ID, 10), ""); !strings.Contains(svg, "not found") || strings.Contains(svg, "Secret") {
		t.Fatalf("hidden monitor leaked: %s", svg)
	}
	p.Published = false
	h.st.SaveStatusPage(context.Background(), p)
	if _, svg, _ := get(t, h.URL+"/api/public/badge/acme/1", ""); !strings.Contains(svg, "not found") {
		t.Fatalf("unpublished page badge: %s", svg)
	}
}

func TestBackupAPI(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	// Download a backup, then upload it again as a restore.
	req, _ := http.NewRequest("GET", h.URL+"/api/backups/download", nil)
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(data) < 100 || data[0] != 0x1f || !strings.Contains(resp.Header.Get("Content-Disposition"), "mindon-") {
		t.Fatalf("download: %d %d bytes", resp.StatusCode, len(data))
	}
	upload := func(body []byte, csrf string) int {
		req, _ := http.NewRequest("POST", h.URL+"/api/backups/restore", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/gzip")
		req.Header.Set("X-CSRF-Token", csrf)
		resp, err := h.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := upload(data, "wrong"); code != http.StatusForbidden {
		t.Fatalf("restore without CSRF: %d", code)
	}
	if code := upload([]byte("nope"), h.csrf); code != http.StatusBadRequest {
		t.Fatalf("restore garbage: %d", code)
	}
	if code := upload(data, h.csrf); code != http.StatusAccepted {
		t.Fatalf("restore: %d", code)
	}
	// Settings round trip with the secret redacted.
	code, out := h.do(t, "PUT", "/api/backups/settings", backup.Settings{Enabled: true, EveryHours: 24, Keep: 3, Target: "s3",
		S3: backup.S3{Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "AK", SecretKey: "very-secret"}})
	if code != 200 || out["secretSet"] != true {
		t.Fatalf("settings: %d %v", code, out)
	}
	_, out = h.do(t, "GET", "/api/backups", nil)
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "very-secret") || strings.Contains(string(b), "v1:") {
		t.Fatalf("secret leaked: %s", b)
	}
	if code, _ := h.do(t, "PUT", "/api/backups/settings", backup.Settings{EveryHours: 0, Keep: 3, Target: "folder"}); code != http.StatusBadRequest {
		t.Fatalf("bad settings: %d", code)
	}
	// Viewers cannot download the database.
	h.do(t, "POST", "/api/users", map[string]any{"email": "v@example.com", "role": "viewer", "password": "viewer-pass", "mustChangePassword": false})
	v := h.as(t, "v@example.com", "viewer-pass")
	if code, _ := v.do(t, "GET", "/api/backups/download", nil); code != http.StatusForbidden {
		t.Fatalf("viewer download: %d", code)
	}
}

func TestAgentUpdateRefusedWithoutFeature(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	ctx := context.Background()
	h.st.CreateSystem(ctx, store.System{ID: "s1", Name: "box", Status: "pending", CreatedAt: time.Now().UnixMilli()})
	h.st.UpdateSystemInfo(ctx, "s1", protocol.Hello{AgentVersion: "0.4.0", SystemInfo: protocol.SystemInfo{Arch: "amd64"}})
	if code, out := h.do(t, "POST", "/api/systems/s1/update", map[string]any{}); code != http.StatusConflict || !strings.Contains(out["error"].(string), "Docker") {
		t.Fatalf("update docker agent: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", "/api/updates", nil); code != 200 {
		t.Fatalf("updates: %d", code)
	}
}
