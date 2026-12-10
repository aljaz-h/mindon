package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

func TestIncidentsAPI(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	ctx := context.Background()

	var mu sync.Mutex
	var got []notify.Message
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var m notify.Message
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
	}))
	defer hook.Close()
	code, ch := h.do(t, http.MethodPost, "/api/channels", map[string]any{"name": "ops", "type": "webhook", "config": map[string]any{"url": hook.URL}})
	if code != http.StatusOK {
		t.Fatalf("channel: %d %v", code, ch)
	}
	var healthy atomic.Bool
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !healthy.Load() {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer site.Close()
	code, mon := h.do(t, http.MethodPost, "/api/monitors", map[string]any{"name": "api", "type": "http", "intervalSec": 20, "retries": 1, "timeoutSec": 5,
		"channels": []float64{ch["id"].(float64)}, "config": map[string]any{"url": site.URL}})
	if code != http.StatusOK {
		t.Fatalf("monitor: %d %v", code, mon)
	}

	// The monitor goes down: one incident, one message that links to it.
	var list []map[string]any
	waitForLong(t, "incident", func() bool {
		h.raw(t, http.MethodGet, "/api/incidents", nil, &list)
		return len(list) == 1
	})
	inc := list[0]
	id := itoa(int64(inc["id"].(float64)))
	if inc["title"] != "api is down" || inc["status"] != "open" || inc["severity"] != "bad" {
		t.Fatalf("incident = %v", inc)
	}
	waitFor(t, "notification", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 1 })
	mu.Lock()
	if got[0].Incident == 0 || got[0].Kind != "down" {
		t.Fatalf("message = %+v", got[0])
	}
	mu.Unlock()

	var ov map[string]any
	h.raw(t, http.MethodGet, "/api/overview", nil, &ov)
	if banner := ov["incidents"].([]any); len(banner) != 1 {
		t.Fatalf("overview incidents = %v", ov["incidents"])
	}

	// Acknowledge, note, silence.
	for _, a := range []struct {
		path string
		body map[string]any
	}{{"ack", map[string]any{}}, {"note", map[string]any{"text": "looking"}}, {"silence", map[string]any{"minutes": 60}}} {
		if code, out := h.do(t, http.MethodPost, "/api/incidents/"+id+"/"+a.path, a.body); code != http.StatusOK {
			t.Fatalf("%s: %d %v", a.path, code, out)
		}
	}
	var detail struct {
		Incident      store.Incident        `json:"incident"`
		Alerts        []store.Alert         `json:"alerts"`
		Events        []store.IncidentEvent `json:"events"`
		Notifications []store.Notification  `json:"notifications"`
		Linked        []linkedItem          `json:"linked"`
	}
	waitFor(t, "notification logged", func() bool {
		h.raw(t, http.MethodGet, "/api/incidents/"+id, nil, &detail)
		return len(detail.Notifications) == 1
	})
	if detail.Incident.Status != "acknowledged" || detail.Incident.SilencedUntil == 0 || len(detail.Alerts) != 1 {
		t.Fatalf("detail = %+v", detail.Incident)
	}
	var texts []string
	for _, e := range detail.Events {
		texts = append(texts, e.Text)
	}
	all := strings.Join(texts, "\n")
	for _, want := range []string{"incident opened", "Acknowledged by", "looking", "Silenced for 1h"} {
		if !strings.Contains(all, want) {
			t.Errorf("timeline lacks %q:\n%s", want, all)
		}
	}
	if len(detail.Linked) == 0 || detail.Linked[0].Kind != "monitor" || detail.Linked[0].Status != "bad" {
		t.Fatalf("linked = %+v", detail.Linked)
	}

	// Recovery while silenced resolves without a message.
	healthy.Store(true)
	// Restart the monitor so it checks again soon.
	mid := itoa(int64(mon["id"].(float64)))
	h.do(t, http.MethodPost, "/api/monitors/"+mid+"/pause", map[string]any{"paused": true})
	h.do(t, http.MethodPost, "/api/monitors/"+mid+"/pause", map[string]any{"paused": false})
	waitForLong(t, "resolved", func() bool {
		h.raw(t, http.MethodGet, "/api/incidents/"+id, nil, &detail)
		return detail.Incident.Status == "resolved"
	})
	mu.Lock()
	if len(got) != 1 {
		t.Fatalf("silenced incident sent %d messages", len(got))
	}
	mu.Unlock()

	// Rules: list (with metrics), validate, create, delete.
	var rl struct {
		Rules   []store.AlertRule `json:"rules"`
		Metrics []map[string]any  `json:"metrics"`
	}
	h.raw(t, http.MethodGet, "/api/alert-rules", nil, &rl)
	if len(rl.Metrics) == 0 {
		t.Fatal("no metrics listed")
	}
	if code, _ := h.do(t, http.MethodPost, "/api/alert-rules", map[string]any{"scope": "system", "metric": "bogus"}); code != http.StatusBadRequest {
		t.Fatalf("bogus metric accepted: %d", code)
	}
	code, rule := h.do(t, http.MethodPost, "/api/alert-rules", map[string]any{"name": "CPU hot", "scope": "system", "metric": "cpu", "operator": ">",
		"threshold": 90, "forSec": 300, "severity": "warn", "enabled": true})
	if code != http.StatusOK || rule["name"] != "CPU hot" {
		t.Fatalf("create rule: %d %v", code, rule)
	}
	if code, _ := h.do(t, http.MethodDelete, "/api/alert-rules/"+itoa(int64(rule["id"].(float64))), nil); code != http.StatusNoContent {
		t.Fatalf("delete rule: %d", code)
	}

	// Silences and quiet hours.
	if code, _ := h.do(t, http.MethodPost, "/api/silences", map[string]any{"minutes": 30}); code != http.StatusBadRequest {
		t.Fatal("silence without a target accepted")
	}
	code, sil := h.do(t, http.MethodPost, "/api/silences", map[string]any{"systemId": "x", "minutes": 30, "reason": "upgrade"})
	if code != http.StatusOK {
		t.Fatalf("silence: %d %v", code, sil)
	}
	if code, _ := h.do(t, http.MethodPut, "/api/settings/quiet-hours", map[string]any{"enabled": true, "from": "25:00", "to": "07:00"}); code != http.StatusBadRequest {
		t.Fatal("bad quiet hours accepted")
	}
	if code, out := h.do(t, http.MethodPut, "/api/settings/quiet-hours", map[string]any{"enabled": true, "from": "22:00", "to": "07:00", "tz": "Europe/Ljubljana"}); code != http.StatusOK {
		t.Fatalf("quiet hours: %d %v", code, out)
	}
	var sl struct {
		Silences   []store.Silence `json:"silences"`
		QuietHours map[string]any  `json:"quietHours"`
	}
	h.raw(t, http.MethodGet, "/api/silences", nil, &sl)
	if len(sl.Silences) != 1 || sl.QuietHours["tz"] != "Europe/Ljubljana" {
		t.Fatalf("silences = %+v", sl)
	}
	if code, _ := h.do(t, http.MethodDelete, "/api/silences/"+itoa(int64(sil["id"].(float64))), nil); code != http.StatusNoContent {
		t.Fatalf("end silence: %d", code)
	}
	_ = ctx
}

func waitForLong(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
