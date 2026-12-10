package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// monitorView is a monitor plus its uptime figures and recent checks.
type monitorView struct {
	store.Monitor
	store.UptimeStats
	Target string `json:"target"`
	// Recent holds the last checks, oldest first, for the status strip.
	Recent  []store.CheckRecord `json:"recent"`
	PushURL string              `json:"pushUrl,omitempty"`
}

const masked = "••••••"

// secretMonitorFields are hidden from viewers.
var secretMonitorFields = []string{"authPass", "authToken", "headers"}

func idParam(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	return id, err == nil && id > 0
}

func canEdit(r *http.Request) bool {
	u, ok := currentUser(r)
	return ok && (u.Role == "admin" || u.Role == "editor")
}

func (s *Server) view(ctx context.Context, r *http.Request, m store.Monitor, stats map[int64]store.UptimeStats, recent int) monitorView {
	v := monitorView{Monitor: m, UptimeStats: stats[m.ID]}
	if cfg, err := monitor.ParseConfig(m.Type, m.Config); err == nil {
		v.Target = cfg.Target(m.Type)
	}
	if m.Type == "push" && m.PushToken != "" && canEdit(r) {
		v.PushURL = s.hubURL(r) + "/push/" + m.PushToken
	}
	if !canEdit(r) {
		v.PushToken = ""
		v.Config = maskJSON(m.Config, secretMonitorFields)
	}
	if recent > 0 {
		checks, _ := s.Store.RecentChecks(ctx, m.ID, recent)
		slices.Reverse(checks)
		v.Recent = checks
	}
	return v
}

// maskJSON replaces the given top-level fields with a placeholder.
func maskJSON(raw json.RawMessage, fields []string) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return json.RawMessage("{}")
	}
	for _, f := range fields {
		if v, ok := m[f]; ok && v != "" && v != nil {
			m[f] = masked
		}
	}
	b, _ := json.Marshal(m)
	return b
}

// unmaskJSON restores fields the client sent back as the placeholder.
func unmaskJSON(in, old json.RawMessage, fields []string) json.RawMessage {
	var n, o map[string]any
	if json.Unmarshal(in, &n) != nil || json.Unmarshal(old, &o) != nil {
		return in
	}
	for _, f := range fields {
		if n[f] == masked {
			n[f] = o[f]
		}
	}
	b, _ := json.Marshal(n)
	return b
}

func (s *Server) listMonitors(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Monitors(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load monitors")
		return
	}
	stats, err := s.Store.MonitorStats(r.Context(), time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load uptime")
		return
	}
	out := make([]monitorView, 0, len(list))
	for _, m := range list {
		out = append(out, s.view(r.Context(), r, m, stats, 40))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getMonitor(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	m, err := s.Store.Monitor(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "monitor not found")
		return
	}
	stats, _ := s.Store.MonitorStats(r.Context(), time.Now())
	notes, _ := s.Store.Notifications(r.Context(), id, 20)
	mine, _ := s.Store.Events(r.Context(), store.EventFilter{Source: "monitor", Ref: fmt.Sprintf(`{"monitorId":%d}`, id)}, 20)
	writeJSON(w, http.StatusOK, map[string]any{
		"monitor":       s.view(r.Context(), r, m, stats, 100),
		"notifications": notes,
		"events":        mine,
	})
}

func (s *Server) monitorSeries(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	ranges := map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "90d": 90 * 24 * time.Hour}
	d, ok := ranges[r.URL.Query().Get("range")]
	if !ok {
		d = 24 * time.Hour
	}
	pts, err := s.Store.MonitorSeries(r.Context(), id, time.Now().Add(-d))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load history")
		return
	}
	writeJSON(w, http.StatusOK, pts)
}

type monitorInput struct {
	Name             string          `json:"name"`
	Type             string          `json:"type"`
	Config           json.RawMessage `json:"config"`
	IntervalSec      int             `json:"intervalSec"`
	RetryIntervalSec int             `json:"retryIntervalSec"`
	Retries          int             `json:"retries"`
	TimeoutSec       int             `json:"timeoutSec"`
	Enabled          *bool           `json:"enabled"`
	Group            string          `json:"group"`
	Tags             []string        `json:"tags"`
	SystemID         string          `json:"systemId"`
	ContainerName    string          `json:"containerName"`
	Channels         []int64         `json:"channels"`
}

func (in *monitorInput) validate(ctx context.Context, st *store.Store) string {
	in.Name = strings.TrimSpace(in.Name)
	// Omitted timing fields get the same defaults as the form.
	if in.IntervalSec == 0 {
		in.IntervalSec = 60
	}
	if in.Retries == 0 {
		in.Retries = 3
	}
	if in.TimeoutSec == 0 {
		in.TimeoutSec = min(10, in.IntervalSec-1)
	}
	switch {
	case in.Name == "" || len(in.Name) > 100:
		return "name must be 1–100 characters"
	case !slices.Contains(monitor.Types, in.Type):
		return "unknown monitor type"
	case in.IntervalSec < 20 || in.IntervalSec > 86400:
		return "check interval must be between 20 seconds and 24 hours"
	case in.RetryIntervalSec != 0 && (in.RetryIntervalSec < 5 || in.RetryIntervalSec > in.IntervalSec):
		return "retry interval must be between 5 seconds and the check interval"
	case in.Retries < 1 || in.Retries > 20:
		return "failed checks before down must be between 1 and 20"
	case in.TimeoutSec < 1 || in.TimeoutSec > 120 || in.TimeoutSec >= in.IntervalSec:
		return "timeout must be between 1 and 120 seconds and shorter than the interval"
	case len(in.Group) > 60 || len(in.Tags) > 20:
		return "group or tags too long"
	}
	if in.RetryIntervalSec == 0 {
		in.RetryIntervalSec = min(in.IntervalSec, 20)
	}
	if len(in.Config) == 0 {
		in.Config = json.RawMessage("{}")
	}
	if _, err := monitor.ParseConfig(in.Type, in.Config); err != nil {
		return err.Error()
	}
	if in.SystemID != "" {
		if _, err := st.System(ctx, in.SystemID); err != nil {
			return "unknown server"
		}
	} else {
		in.ContainerName = ""
	}
	if in.Type == "docker" && (in.SystemID == "" || in.ContainerName == "") {
		return "pick the server and container to watch"
	}
	return ""
}

func (s *Server) saveMonitor(w http.ResponseWriter, r *http.Request) {
	var in monitorInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	m := store.Monitor{}
	if id, ok := idParam(r, "id"); ok {
		old, err := s.Store.Monitor(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "monitor not found")
			return
		}
		m = old
		in.Config = unmaskJSON(in.Config, old.Config, secretMonitorFields)
	}
	if msg := in.validate(r.Context(), s.Store); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	m.Name, m.Type, m.Config = in.Name, in.Type, in.Config
	m.IntervalSec, m.RetryIntervalSec, m.Retries, m.TimeoutSec = in.IntervalSec, in.RetryIntervalSec, in.Retries, in.TimeoutSec
	m.Enabled = in.Enabled == nil || *in.Enabled
	m.Group, m.Tags, m.SystemID, m.ContainerName = strings.TrimSpace(in.Group), in.Tags, in.SystemID, strings.TrimSpace(in.ContainerName)
	m.Channels = in.Channels
	if m.Type == "push" && m.PushToken == "" {
		m.PushToken = randomToken(16)
	} else if m.Type != "push" {
		m.PushToken = ""
	}
	saved, err := s.Store.SaveMonitor(r.Context(), m)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save monitor")
		return
	}
	s.audit(r, "monitor.save", saved.Name, saved.Type, true)
	s.Monitors.Reload(r.Context(), saved.ID)
	stats, _ := s.Store.MonitorStats(r.Context(), time.Now())
	writeJSON(w, http.StatusOK, s.view(r.Context(), r, saved, stats, 0))
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) deleteMonitor(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	m, err := s.Store.Monitor(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "monitor not found")
		return
	}
	if err := s.Store.DeleteMonitor(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete monitor")
		return
	}
	s.Monitors.Reload(r.Context(), id)
	s.audit(r, "monitor.delete", m.Name, m.Type, true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) pauseMonitor(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var in struct {
		Paused bool `json:"paused"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := s.Store.Monitor(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "monitor not found")
		return
	}
	if err := s.Store.SetMonitorEnabled(r.Context(), id, !in.Paused); err != nil {
		writeError(w, http.StatusInternalServerError, "could not update monitor")
		return
	}
	s.Monitors.Reload(r.Context(), id)
	s.audit(r, "monitor."+map[bool]string{true: "pause", false: "resume"}[in.Paused], m.Name, "", true)
	w.WriteHeader(http.StatusNoContent)
}

// testMonitor runs one check with unsaved settings, for the editor's "Test"
// button.
func (s *Server) testMonitor(w http.ResponseWriter, r *http.Request) {
	var in monitorInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if id, ok := idParam(r, "id"); ok {
		if old, err := s.Store.Monitor(r.Context(), id); err == nil {
			in.Config = unmaskJSON(in.Config, old.Config, secretMonitorFields)
		}
	}
	if in.Type == "push" {
		writeError(w, http.StatusBadRequest, "push monitors wait for your job to call their URL")
		return
	}
	cfg, err := monitor.ParseConfig(in.Type, in.Config)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	timeout := time.Duration(min(max(in.TimeoutSec, 1), 30)) * time.Second
	res := s.Checker.Check(r.Context(), monitor.Spec{Type: in.Type, Config: cfg, Timeout: timeout, SystemID: in.SystemID, ContainerName: in.ContainerName})
	writeJSON(w, http.StatusOK, map[string]any{"ok": res.OK, "msg": res.Msg, "latencyMs": res.LatencyMS, "certExpiresAt": res.CertExpires})
}

// push receives heartbeats: GET or POST /push/{token}?status=up|down&msg=…&ping=…
func (s *Server) push(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res := monitor.Result{OK: q.Get("status") != "down", Msg: q.Get("msg")}
	if res.Msg == "" {
		res.Msg = map[bool]string{true: "push received", false: "push reported down"}[res.OK]
	}
	res.Msg = truncate(res.Msg, 200)
	if p, err := strconv.ParseFloat(q.Get("ping"), 64); err == nil && p >= 0 {
		res.LatencyMS = &p
	}
	if err := s.Monitors.Push(r.Context(), chi.URLParam(r, "token"), res); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	id, _ := int64Param(r, "monitorId")
	list, err := s.Store.Notifications(r.Context(), id, 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load notifications")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// Maintenance windows.

func (s *Server) listMaintenance(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Maintenances(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load maintenance windows")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) saveMaintenance(w http.ResponseWriter, r *http.Request) {
	var in store.Maintenance
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.ID, _ = idParam(r, "id")
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case in.Name == "" || len(in.Name) > 100:
		writeError(w, http.StatusBadRequest, "name must be 1–100 characters")
		return
	case in.EndsAt <= in.StartsAt:
		writeError(w, http.StatusBadRequest, "the window must end after it starts")
		return
	case in.Recurrence != "none" && in.Recurrence != "daily" && in.Recurrence != "weekly":
		writeError(w, http.StatusBadRequest, "repeat must be none, daily or weekly")
		return
	case in.Recurrence == "daily" && in.EndsAt-in.StartsAt >= 24*time.Hour.Milliseconds(),
		in.Recurrence == "weekly" && in.EndsAt-in.StartsAt >= 7*24*time.Hour.Milliseconds():
		writeError(w, http.StatusBadRequest, "a repeating window must be shorter than its period")
		return
	}
	saved, err := s.Store.SaveMaintenance(r.Context(), in)
	if store.IsNotFound(err) {
		writeError(w, http.StatusNotFound, "window not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save window")
		return
	}
	s.audit(r, "maintenance.save", saved.Name, "", true)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteMaintenance(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r, "id")
	if err := s.Store.DeleteMaintenance(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "window not found")
		return
	}
	s.audit(r, "maintenance.delete", strconv.FormatInt(id, 10), "", true)
	w.WriteHeader(http.StatusNoContent)
}
