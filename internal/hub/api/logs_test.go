package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// fakeAgent answers relay requests the way a real agent would.
type fakeAgent struct {
	h        *testHub
	systemID string

	mu      sync.Mutex
	actions []protocol.ActionRun
	streams map[string]context.CancelFunc
}

func (f *fakeAgent) reply(typ string, payload any) {
	e, _ := protocol.New(typ, payload)
	f.h.relay.Handle(f.systemID, e)
}

func (f *fakeAgent) Send(_ context.Context, env protocol.Envelope) error {
	switch env.Type {
	case protocol.TypeLogsSubscribe:
		var req protocol.LogsSubscribe
		_ = env.Decode(&req)
		ctx, cancel := context.WithCancel(context.Background())
		f.mu.Lock()
		f.streams[req.Sub] = cancel
		f.mu.Unlock()
		go func() {
			now := time.Now().UnixMilli()
			f.reply(protocol.TypeLogsChunk, protocol.LogsChunk{Sub: req.Sub, Lines: []protocol.LogLine{
				{TS: now - 2000, Stream: "out", Msg: "INFO started"},
				{TS: now - 1000, Stream: "err", Msg: "panic: boom"},
			}})
			for i := 0; ; i++ {
				select {
				case <-ctx.Done():
					return
				case <-time.After(50 * time.Millisecond):
				}
				f.reply(protocol.TypeLogsChunk, protocol.LogsChunk{Sub: req.Sub, Lines: []protocol.LogLine{
					{TS: time.Now().UnixMilli(), Stream: "out", Msg: "WARN container killed: OOMKilled"},
				}})
			}
		}()
	case protocol.TypeLogsUnsubscribe:
		var req protocol.LogsUnsubscribe
		_ = env.Decode(&req)
		f.mu.Lock()
		if c := f.streams[req.Sub]; c != nil {
			c()
		}
		f.mu.Unlock()
	case protocol.TypeActionRun:
		var req protocol.ActionRun
		_ = env.Decode(&req)
		f.mu.Lock()
		f.actions = append(f.actions, req)
		f.mu.Unlock()
		go f.reply(protocol.TypeActionResult, protocol.ActionResult{ID: req.ID, OK: true, Message: "Restarted"})
	case protocol.TypeExecStart:
		var req protocol.ExecStart
		_ = env.Decode(&req)
		go f.reply(protocol.TypeExecOutput, protocol.ExecData{Session: req.Session, Data: []byte("$ ")})
	case protocol.TypeExecInput:
		var req protocol.ExecData
		_ = env.Decode(&req)
		go func() {
			f.reply(protocol.TypeExecOutput, protocol.ExecData{Session: req.Session, Data: append([]byte("echo:"), req.Data...)})
			if strings.Contains(string(req.Data), "exit") {
				f.reply(protocol.TypeExecExit, protocol.ExecExit{Session: req.Session, Code: 0})
			}
		}()
	}
	return nil
}

// withFakeSystem adds an online system with one running container "api".
func withFakeSystem(t *testing.T, h *testHub) (*fakeAgent, int64) {
	t.Helper()
	ctx := context.Background()
	if err := h.st.CreateSystem(ctx, store.System{ID: "sys1", Name: "box", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	hello := protocol.Hello{AgentVersion: "test", ProtocolMajor: 1, Features: []string{protocol.FeatureLogs, protocol.FeatureActions, protocol.FeatureExec}}
	if err := h.in.Hello(ctx, "sys1", hello); err != nil {
		t.Fatal(err)
	}
	env, _ := protocol.New(protocol.TypeMetricsContainers, protocol.ContainerMetrics{Containers: []protocol.ContainerStat{
		{DockerID: "abc123", Name: "api", Image: "me/api:1", State: "running"},
	}})
	if err := h.in.Handle(ctx, "sys1", env); err != nil {
		t.Fatal(err)
	}
	f := &fakeAgent{h: h, systemID: "sys1", streams: map[string]context.CancelFunc{}}
	h.relay.Attach("sys1", f)
	return f, h.st.ContainerIDByName(ctx, "sys1", "api")
}

func (h *testHub) dialWS(t *testing.T, ctx context.Context, path string) *websocket.Conn {
	t.Helper()
	hdr := http.Header{}
	for _, c := range h.client.Jar.Cookies(mustURL(h.URL)) {
		hdr.Add("Cookie", c.Name+"="+c.Value)
	}
	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(h.URL, "http")+path, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("dial %s: %v (%d)", path, err, status)
	}
	return conn
}

func TestLiveLogsOverBrowserSocket(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	_, cid := withFakeSystem(t, h)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn := h.dialWS(t, ctx, "/api/ws")
	defer conn.CloseNow()

	req, _ := json.Marshal(map[string]any{"type": "logs.subscribe", "sub": "pane1", "containerId": cid, "tail": 300})
	if err := conn.Write(ctx, websocket.MessageText, req); err != nil {
		t.Fatal(err)
	}
	var levels []string
	for len(levels) < 3 {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var msg struct {
			Type    string   `json:"type"`
			Payload logChunk `json:"payload"`
		}
		_ = json.Unmarshal(data, &msg)
		if msg.Type != "logs.chunk" {
			continue
		}
		if msg.Payload.Sub != "pane1" || msg.Payload.Error != "" {
			t.Fatalf("chunk: %+v", msg.Payload)
		}
		for _, l := range msg.Payload.Lines {
			levels = append(levels, l.Level)
		}
	}
	if levels[0] != "info" || levels[1] != "error" || levels[2] != "warn" {
		t.Fatalf("levels = %v", levels)
	}

	// Unknown containers end the stream with an error.
	req, _ = json.Marshal(map[string]any{"type": "logs.subscribe", "sub": "bad", "containerId": 9999})
	_ = conn.Write(ctx, websocket.MessageText, req)
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"sub":"bad"`) {
			if !strings.Contains(string(data), `"end":true`) {
				t.Fatalf("expected an end marker: %s", data)
			}
			break
		}
	}
}

func TestContainerActionsAreGatedAndAudited(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	f, cid := withFakeSystem(t, h)
	path := "/api/containers/" + itoa(cid) + "/actions"

	// Off by default.
	if code, out := h.do(t, "POST", path, map[string]string{"action": "restart"}); code != http.StatusForbidden || !strings.Contains(out["error"].(string), "turned off") {
		t.Fatalf("action while disabled: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", path, map[string]string{"action": "format-disk"}); code != http.StatusBadRequest {
		t.Fatalf("unknown action: %d", code)
	}
	if code, out := h.do(t, "PUT", "/api/systems/sys1/settings", map[string]any{"actionsEnabled": true}); code != 200 || out["actionsEnabled"] != true {
		t.Fatalf("enable actions: %d %v", code, out)
	}
	code, out := h.do(t, "POST", path, map[string]string{"action": "restart"})
	if code != 200 || out["message"] != "Restarted" {
		t.Fatalf("restart: %d %v", code, out)
	}
	f.mu.Lock()
	if len(f.actions) != 1 || f.actions[0].DockerID != "abc123" || f.actions[0].Action != "restart" {
		t.Fatalf("agent got %+v", f.actions)
	}
	f.mu.Unlock()

	// Everything above is in the audit log, newest first.
	entries, err := h.st.Audit(context.Background(), 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Action+":"+boolStr(e.OK))
	}
	want := "container.restart:ok system.actions:ok container.restart:failed"
	if strings.Join(got, " ") != want {
		t.Fatalf("audit = %v, want %s", got, want)
	}
	if entries[0].UserEmail != "admin@example.com" || entries[0].Target != "box/api" {
		t.Fatalf("audit entry: %+v", entries[0])
	}

	// Offline systems refuse.
	h.relay.Detach("sys1", f)
	if code, _ := h.do(t, "POST", path, map[string]string{"action": "restart"}); code != http.StatusConflict {
		t.Fatalf("offline: %d", code)
	}
}

func TestShellBridge(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	_, cid := withFakeSystem(t, h)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hdr := http.Header{}
	for _, c := range h.client.Jar.Cookies(mustURL(h.URL)) {
		hdr.Add("Cookie", c.Name+"="+c.Value)
	}
	u := "ws" + strings.TrimPrefix(h.URL, "http") + "/api/containers/" + itoa(cid) + "/shell?cols=80&rows=24"
	if _, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: hdr}); err == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("shell should be refused while actions are off: %v", err)
	}
	h.do(t, "PUT", "/api/systems/sys1/settings", map[string]any{"actionsEnabled": true})
	conn := h.dialWS(t, ctx, "/api/containers/"+itoa(cid)+"/shell?cols=80&rows=24")
	defer conn.CloseNow()
	_ = conn.Write(ctx, websocket.MessageBinary, []byte("exit\n"))
	var out strings.Builder
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		if typ == websocket.MessageBinary {
			out.Write(data)
			continue
		}
		if !strings.Contains(string(data), `"exit"`) {
			t.Fatalf("unexpected text frame %s", data)
		}
		break
	}
	if !strings.Contains(out.String(), "echo:exit") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestStorageAndPatternAlerts(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	_, cid := withFakeSystem(t, h)
	if code, out := h.do(t, "POST", "/api/log-alerts", map[string]any{"name": "OOM", "pattern": "OOM(", "threshold": 3, "windowSec": 60}); code != http.StatusBadRequest {
		t.Fatalf("bad regex accepted: %d %v", code, out)
	}
	if code, out := h.do(t, "POST", "/api/log-alerts", map[string]any{"name": "OOM", "pattern": "OOM|killed", "threshold": 3, "windowSec": 60, "cooldownSec": 600, "enabled": true}); code != 200 {
		t.Fatalf("create alert: %d %v", code, out)
	}
	if code, _ := h.do(t, "PUT", "/api/systems/sys1/settings", map[string]any{"logStorage": true}); code != 200 {
		t.Fatal("enable storage")
	}
	h.logs.Reconcile()

	// The follower stores lines and the alert fires once after 3 matches.
	waitFor(t, "stored lines", func() bool {
		code, out := h.do(t, "GET", "/api/logs/search?q=killed&containers="+itoa(cid), nil)
		lines, _ := out["lines"].([]any)
		return code == 200 && len(lines) >= 3
	})
	waitFor(t, "alert event", func() bool {
		evs, _ := h.st.Events(context.Background(), store.EventFilter{Kind: "logs.alert"}, 10)
		return len(evs) == 1 && strings.Contains(evs[0].Text, "fired 3×") && evs[0].ContainerID == cid
	})
	time.Sleep(300 * time.Millisecond)
	if evs, _ := h.st.Events(context.Background(), store.EventFilter{Kind: "logs.alert"}, 10); len(evs) != 1 {
		t.Fatalf("cooldown should hold further alerts, got %d", len(evs))
	}
	code, out := h.do(t, "GET", "/api/containers/"+itoa(cid), nil)
	if code != 200 || out["storesLogs"] != true || out["lastAlert"] == nil {
		t.Fatalf("container detail: %d %v", code, out)
	}

	// Per-container override turns storage off again.
	if code, out := h.do(t, "PATCH", "/api/containers/"+itoa(cid), map[string]any{"logStorage": "off"}); code != 200 || out["storesLogs"] != false {
		t.Fatalf("override: %d %v", code, out)
	}
	code, out = h.do(t, "GET", "/api/logs/settings", nil)
	if code != 200 || out["retentionDays"].(float64) != 7 {
		t.Fatalf("settings: %d %v", code, out)
	}
	if code, _ := h.do(t, "PUT", "/api/logs/settings", map[string]any{"retentionDays": 0, "dailyCapMB": 10}); code != http.StatusBadRequest {
		t.Fatal("zero retention accepted")
	}
	if code, out := h.do(t, "PUT", "/api/logs/settings", map[string]any{"retentionDays": 3, "dailyCapMB": 10}); code != 200 || out["retentionDays"].(float64) != 3 {
		t.Fatalf("save settings: %d %v", code, out)
	}
	resp, err := h.client.Get(h.URL + "/api/logs/export?container=" + itoa(cid))
	if err != nil || resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), `attachment; filename="api-`) {
		t.Fatalf("export: %v %v", err, resp)
	}
	resp.Body.Close()
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func boolStr(ok bool) string {
	if ok {
		return "ok"
	}
	return "failed"
}
