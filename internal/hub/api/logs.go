package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/logs"
	"github.com/aljaz-h/mindon/internal/hub/logstore"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

func int64Param(r *http.Request, name string) (int64, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil
}

// searchLogs runs a stored-log search.
// GET /api/logs/search?containers=1,2&q=timeout&regex=1&level=warn&levels=error,fatal,unknown&stream=err&from=&to=&limit=
func (s *Server) searchLogs(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	q := logstore.Query{Text: qs.Get("q"), Regex: qs.Get("regex") == "1", MinLevel: qs.Get("level"), Stream: qs.Get("stream")}
	if v := qs.Get("levels"); v != "" {
		// "unknown" stands for lines without a level.
		for _, l := range strings.Split(v, ",") {
			if l = strings.TrimSpace(l); l == "unknown" {
				q.Levels = append(q.Levels, "")
			} else if l != "" {
				q.Levels = append(q.Levels, l)
			}
		}
	}
	for _, part := range strings.Split(qs.Get("containers"), ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "containers must be a list of ids")
			return
		}
		q.Containers = append(q.Containers, id)
	}
	var ok1, ok2, ok3 bool
	q.From, ok1 = int64Param(r, "from")
	q.To, ok2 = int64Param(r, "to")
	limit, ok3 := int64Param(r, "limit")
	if !ok1 || !ok2 || !ok3 {
		writeError(w, http.StatusBadRequest, "from, to and limit must be numbers")
		return
	}
	q.Limit = int(limit)
	start := time.Now()
	res, err := s.Logs.Store().Search(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if res.Lines == nil {
		res.Lines = []logstore.Line{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": res.Lines, "more": res.More, "partial": res.Partial, "tookMs": time.Since(start).Milliseconds()})
}

// logsAround returns stored lines around a time, for "jump to time".
// GET /api/logs/around?container=1&ts=…
func (s *Server) logsAround(w http.ResponseWriter, r *http.Request) {
	id, ok1 := int64Param(r, "container")
	ts, ok2 := int64Param(r, "ts")
	if !ok1 || !ok2 || id == 0 || ts == 0 {
		writeError(w, http.StatusBadRequest, "container and ts are required")
		return
	}
	lines, err := s.Logs.Store().Around(r.Context(), id, ts, 300)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read stored logs")
		return
	}
	if lines == nil {
		lines = []logstore.Line{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

// exportLogs downloads stored lines of one container as a .log file.
// GET /api/logs/export?container=1&from=&to=
func (s *Server) exportLogs(w http.ResponseWriter, r *http.Request) {
	id, ok1 := int64Param(r, "container")
	from, ok2 := int64Param(r, "from")
	to, ok3 := int64Param(r, "to")
	if !ok1 || !ok2 || !ok3 || id == 0 {
		writeError(w, http.StatusBadRequest, "container is required")
		return
	}
	c, err := s.Store.Container(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "container not found")
		return
	}
	if to == 0 {
		to = time.Now().UnixMilli()
	}
	if from == 0 {
		from = to - int64(s.Logs.Settings().RetentionDays)*24*3600*1000
	}
	name := fmt.Sprintf("%s-%s.log", safeName(c.Name), time.UnixMilli(to).UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_ = s.Logs.Store().Export(r.Context(), w, id, from, to)
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func safeName(s string) string { return unsafeChars.ReplaceAllString(s, "_") }

type logSettingsResponse struct {
	logs.Settings
	Days      []logstore.DayStat `json:"days"`
	Following int                `json:"following"`
}

func (s *Server) getLogSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, logSettingsResponse{Settings: s.Logs.Settings(), Days: s.Logs.Store().Stats(), Following: s.Logs.Following()})
}

func (s *Server) putLogSettings(w http.ResponseWriter, r *http.Request) {
	var in logs.Settings
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Logs.SetSettings(r.Context(), in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "logs.settings", "", fmt.Sprintf("retention %d days, daily cap %d MB", in.RetentionDays, in.DailyCapMB), true)
	s.Logs.Prune(time.Now())
	s.getLogSettings(w, r)
}

// Log alert rules.

func (s *Server) listLogAlerts(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.LogAlerts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load alerts")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type logAlertInput struct {
	Name          string `json:"name"`
	SystemID      string `json:"systemId"`
	ContainerName string `json:"containerName"`
	Pattern       string `json:"pattern"`
	Threshold     int    `json:"threshold"`
	WindowSec     int    `json:"windowSec"`
	CooldownSec   int    `json:"cooldownSec"`
	Enabled       bool   `json:"enabled"`
}

func (in *logAlertInput) toAlert() (store.LogAlert, string) {
	a := store.LogAlert{Name: strings.TrimSpace(in.Name), SystemID: in.SystemID, ContainerName: strings.TrimSpace(in.ContainerName),
		Pattern: in.Pattern, Threshold: in.Threshold, WindowSec: in.WindowSec, CooldownSec: in.CooldownSec, Enabled: in.Enabled}
	if a.Pattern == "" {
		return a, "enter a pattern (a regular expression)"
	}
	if _, err := logs.Compile(a.Pattern); err != nil {
		return a, err.Error()
	}
	if a.Name == "" {
		a.Name = a.Pattern
	}
	if len(a.Name) > 80 {
		return a, "keep the name under 80 characters"
	}
	if a.Threshold < 1 || a.Threshold > 100000 {
		return a, "the count must be at least 1"
	}
	if a.WindowSec < 10 || a.WindowSec > 86400 {
		return a, "the window must be between 10 seconds and 24 hours"
	}
	if a.CooldownSec < 0 || a.CooldownSec > 7*86400 {
		return a, "the quiet period must be between 0 and 7 days"
	}
	return a, ""
}

func (s *Server) saveLogAlert(w http.ResponseWriter, r *http.Request) {
	var in logAlertInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a, msg := in.toAlert()
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if a.SystemID != "" {
		if _, err := s.Store.System(r.Context(), a.SystemID); err != nil {
			writeError(w, http.StatusBadRequest, "unknown server")
			return
		}
	}
	if idStr := chi.URLParam(r, "id"); idStr != "" {
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad id")
			return
		}
		a.ID = id
	}
	saved, err := s.Store.SaveLogAlert(r.Context(), a)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "alert not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save alert")
		return
	}
	_ = s.Logs.ReloadRules(r.Context())
	s.audit(r, "log_alert.save", saved.Name, saved.Pattern, true)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteLogAlert(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	a, err := s.Store.LogAlert(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "alert not found")
		return
	}
	if err := s.Store.DeleteLogAlert(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete alert")
		return
	}
	_ = s.Logs.ReloadRules(r.Context())
	s.audit(r, "log_alert.delete", a.Name, a.Pattern, true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	before, ok := int64Param(r, "before")
	if !ok {
		writeError(w, http.StatusBadRequest, "before must be a number")
		return
	}
	list, err := s.Store.Audit(r.Context(), 100, before)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load the audit log")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// audit records an action of the signed-in user.
func (s *Server) audit(r *http.Request, action, target, detail string, ok bool) {
	u, _ := currentUser(r)
	if err := s.Store.AddAudit(r.Context(), store.AuditEntry{UserID: u.ID, UserEmail: u.Label(), IP: clientIP(r), Action: action, Target: target, Detail: detail, OK: ok}); err != nil {
		s.Log.Warn("audit log", "err", err)
	}
}
