package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/incidents"
	"github.com/aljaz-h/mindon/internal/hub/rules"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// incidentRow is an incident in the list (and the overview banner).
type incidentRow struct {
	store.Incident
	Alerts int `json:"alerts"`
	Firing int `json:"firing"`
	// Linked is a short "container api on nas-01 restarted 3× · OOMKilled"
	// line for the banner.
	Linked string `json:"linked"`
}

func (s *Server) incidentRows(ctx context.Context, list []store.Incident) []incidentRow {
	out := make([]incidentRow, 0, len(list))
	for _, inc := range list {
		row := incidentRow{Incident: inc}
		alerts, _ := s.Store.IncidentAlerts(ctx, inc.ID)
		row.Alerts = len(alerts)
		var bits []string
		for _, a := range alerts {
			if a.State == "firing" {
				row.Firing++
			}
			if a.RuleID != 0 && len(bits) < 3 && !slices.Contains(bits, a.Text) {
				bits = append(bits, a.Text)
			}
		}
		if inc.LikelyCause != "" {
			bits = append(bits, inc.LikelyCause)
		}
		row.Linked = strings.Join(bits, " · ")
		out = append(out, row)
	}
	return out
}

func (s *Server) openIncidentRows(ctx context.Context) []incidentRow {
	list, err := s.Store.OpenIncidents(ctx)
	if err != nil {
		return []incidentRow{}
	}
	return s.incidentRows(ctx, list)
}

func (s *Server) listIncidents(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status != "" && status != "open" && status != "resolved" {
		status = ""
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var list []store.Incident
	var err error
	if status == "open" {
		list, err = s.Store.OpenIncidents(r.Context())
	} else {
		list, err = s.Store.Incidents(r.Context(), status, limit)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load incidents")
		return
	}
	writeJSON(w, http.StatusOK, s.incidentRows(r.Context(), list))
}

// incidentDetail is everything the timeline screen shows.
type incidentDetail struct {
	Incident      store.Incident        `json:"incident"`
	Alerts        []store.Alert         `json:"alerts"`
	Events        []store.IncidentEvent `json:"events"`
	Notifications []store.Notification  `json:"notifications"`
	Linked        []linkedItem          `json:"linked"`
	Memory        *memorySeries         `json:"memory"`
	StatusPages   []statusPageRef       `json:"statusPages"`
}

type linkedItem struct {
	Kind   string `json:"kind"` // monitor, container, host
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // tone: ok, warn, bad
	Detail string `json:"detail"`
}

// memorySeries is the sparkline next to the timeline: the container's
// memory as % of its limit, else the host's memory.
type memorySeries struct {
	Label  string    `json:"label"`
	TS     []int64   `json:"ts"`
	Values []float64 `json:"values"`
	Peak   float64   `json:"peak"`
	Marker int64     `json:"marker"` // incident start
}

type statusPageRef struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

func (s *Server) getIncident(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	ctx := r.Context()
	inc, err := s.Store.Incident(ctx, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "incident not found")
		return
	}
	d := incidentDetail{Incident: inc}
	d.Alerts, _ = s.Store.IncidentAlerts(ctx, id)
	d.Events, _ = s.Store.IncidentEvents(ctx, id)
	d.Notifications, _ = s.Store.IncidentNotifications(ctx, id)
	if d.Alerts == nil {
		d.Alerts = []store.Alert{}
	}
	d.Linked, d.Memory = s.linked(ctx, inc, d.Alerts)
	d.StatusPages = s.pagesFor(ctx, inc.RootMonitorID)
	writeJSON(w, http.StatusOK, d)
}

// linked lists the monitor, containers and hosts an incident touches, with
// their state now.
func (s *Server) linked(ctx context.Context, inc store.Incident, alerts []store.Alert) ([]linkedItem, *memorySeries) {
	out := []linkedItem{}
	seen := map[string]bool{}
	type ct struct{ sys, name string }
	var cts []ct
	var systems []string
	addSys := func(id string) {
		if id != "" && !slices.Contains(systems, id) {
			systems = append(systems, id)
		}
	}
	addCt := func(sys, name string) {
		if sys != "" && name != "" && !slices.Contains(cts, ct{sys, name}) {
			cts = append(cts, ct{sys, name})
		}
	}
	monitors := []int64{}
	if inc.RootMonitorID != 0 {
		monitors = append(monitors, inc.RootMonitorID)
	}
	addSys(inc.SystemID)
	addCt(inc.SystemID, inc.ContainerName)
	for _, a := range alerts {
		if a.MonitorID != 0 && !slices.Contains(monitors, a.MonitorID) {
			monitors = append(monitors, a.MonitorID)
		}
		addSys(a.SystemID)
		addCt(a.SystemID, a.ContainerName)
	}
	for _, id := range monitors {
		m, err := s.Store.Monitor(ctx, id)
		if err != nil {
			continue
		}
		addSys(m.SystemID)
		addCt(m.SystemID, m.ContainerName)
		tone := map[string]string{store.MonitorUp: "ok", store.MonitorDown: "bad"}[m.Status]
		if tone == "" {
			tone = "warn"
		}
		detail := m.Status
		if m.Status == store.MonitorDown && m.LastMsg != "" {
			detail = m.LastMsg
		}
		out = append(out, linkedItem{Kind: "monitor", ID: strconv.FormatInt(m.ID, 10), Name: m.Name, Status: tone, Detail: detail})
	}
	var mem *memorySeries
	from := inc.StartedAt - 15*time.Minute.Milliseconds()
	to := time.Now().UnixMilli()
	if inc.ResolvedAt > 0 {
		to = inc.ResolvedAt + 5*time.Minute.Milliseconds()
	}
	for _, c := range cts {
		cid := s.Store.ContainerIDByName(ctx, c.sys, c.name)
		if cid == 0 || seen["c"+strconv.FormatInt(cid, 10)] {
			continue
		}
		seen["c"+strconv.FormatInt(cid, 10)] = true
		row, err := s.Store.Container(ctx, cid)
		if err != nil {
			continue
		}
		tone := "ok"
		switch {
		case row.State != "running":
			tone = "bad"
		case row.Health == "unhealthy" || row.RestartCount > 0:
			tone = "warn"
		}
		detail := row.State
		if row.State != "running" && row.Status != "" {
			detail = row.Status
		}
		if row.RestartCount > 0 {
			detail += fmt.Sprintf(" · %d restarts", row.RestartCount)
		}
		out = append(out, linkedItem{Kind: "container", ID: strconv.FormatInt(cid, 10), Name: c.name, Status: tone, Detail: detail})
		if mem == nil {
			if pts, err := s.Store.ContainerWindow(ctx, cid, from, to); err == nil {
				ms := &memorySeries{Label: "Memory of " + c.name + " (% of limit)", Marker: inc.StartedAt}
				for _, p := range pts {
					if p.MemLimit > 0 {
						ms.TS, ms.Values = append(ms.TS, p.TS), append(ms.Values, p.Mem/p.MemLimit*100)
						ms.Peak = max(ms.Peak, p.Mem/p.MemLimit*100)
					}
				}
				if len(ms.TS) > 1 {
					mem = ms
				}
			}
		}
	}
	for _, id := range systems {
		sys, err := s.Store.System(ctx, id)
		if err != nil {
			continue
		}
		tone := map[string]string{"online": "ok", "offline": "bad"}[sys.Status]
		if tone == "" {
			tone = "warn"
		}
		out = append(out, linkedItem{Kind: "host", ID: sys.ID, Name: sys.Name, Status: tone, Detail: sys.Status})
		if mem == nil {
			if pts, err := s.Store.HostWindow(ctx, id, from, to); err == nil && len(pts) > 1 {
				ms := &memorySeries{Label: "Memory on " + sys.Name, Marker: inc.StartedAt}
				for _, p := range pts {
					ms.TS, ms.Values = append(ms.TS, p.TS), append(ms.Values, p.MemPct)
					ms.Peak = max(ms.Peak, p.MemPct)
				}
				mem = ms
			}
		}
	}
	return out, mem
}

// pagesFor lists status pages that show a monitor.
func (s *Server) pagesFor(ctx context.Context, monitorID int64) []statusPageRef {
	out := []statusPageRef{}
	if monitorID == 0 {
		return out
	}
	pages, _ := s.Store.StatusPages(ctx)
	for _, p := range pages {
		for _, g := range p.Groups {
			if slices.Contains(g.Monitors, monitorID) {
				out = append(out, statusPageRef{ID: p.ID, Title: p.Title})
				break
			}
		}
	}
	return out
}

func (s *Server) incidentAction(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var in struct {
		Minutes int    `json:"minutes"`
		Text    string `json:"text"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	u, _ := currentUser(r)
	ctx := r.Context()
	action := chi.URLParam(r, "action")
	var err error
	switch action {
	case "ack":
		_, err = s.Incidents.Acknowledge(ctx, id, u.Label())
	case "silence":
		if in.Minutes < 0 || in.Minutes > 7*24*60 {
			writeError(w, http.StatusBadRequest, "silence for 0 minutes to 7 days")
			return
		}
		_, err = s.Incidents.Silence(ctx, id, time.Duration(in.Minutes)*time.Minute, u.Label())
	case "note":
		in.Text = strings.TrimSpace(in.Text)
		if in.Text == "" || len(in.Text) > 2000 {
			writeError(w, http.StatusBadRequest, "note must be 1–2000 characters")
			return
		}
		err = s.Incidents.Note(ctx, id, in.Text, u.Label())
	case "correlate":
		err = s.Incidents.Correlate(ctx, id)
	default:
		writeError(w, http.StatusNotFound, "unknown action")
		return
	}
	if err != nil {
		writeError(w, http.StatusNotFound, "incident not found")
		return
	}
	s.audit(r, "incident."+action, strconv.FormatInt(id, 10), in.Text, true)
	inc, _ := s.Store.Incident(ctx, id)
	writeJSON(w, http.StatusOK, inc)
}

// postIncident publishes an incident on the status pages showing its monitor.
func (s *Server) postIncident(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var in struct {
		Pages []int64 `json:"pages"`
		Title string  `json:"title"`
		Body  string  `json:"body"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	inc, err := s.Store.Incident(ctx, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "incident not found")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		in.Title = inc.Title
	}
	if len(in.Title) > 200 || len(in.Body) > 10000 {
		writeError(w, http.StatusBadRequest, "title or message too long")
		return
	}
	if len(in.Pages) == 0 {
		for _, p := range s.pagesFor(ctx, inc.RootMonitorID) {
			in.Pages = append(in.Pages, p.ID)
		}
	}
	if len(in.Pages) == 0 {
		writeError(w, http.StatusBadRequest, "no status page shows this incident's monitor")
		return
	}
	status := "investigating"
	if inc.Status == "resolved" {
		status = "resolved"
	} else if inc.LikelyCause != "" {
		status = "identified"
	}
	var names []string
	for _, pid := range in.Pages {
		p, err := s.Store.StatusPage(ctx, pid)
		if err != nil {
			writeError(w, http.StatusNotFound, "status page not found")
			return
		}
		if _, err := s.Store.SaveStatusIncident(ctx, store.StatusIncident{PageID: pid, Title: in.Title, Body: in.Body, Status: status}); err != nil {
			writeError(w, http.StatusInternalServerError, "could not post")
			return
		}
		names = append(names, p.Title)
	}
	u, _ := currentUser(r)
	_ = s.Incidents.Note(ctx, id, "posted to status page "+strings.Join(names, ", "), u.Label())
	s.audit(r, "incident.post", strconv.FormatInt(id, 10), strings.Join(names, ", "), true)
	writeJSON(w, http.StatusOK, map[string]any{"pages": names})
}

// Rules.

func (s *Server) listAlertRules(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.AlertRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load rules")
		return
	}
	firing, _ := s.Store.FiringAlerts(r.Context())
	if firing == nil {
		firing = []store.Alert{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": list, "metrics": rules.Metrics, "firing": firing})
}

func (s *Server) saveAlertRule(w http.ResponseWriter, r *http.Request) {
	var in store.AlertRule
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.ID, _ = idParam(r, "id")
	if err := rules.Validate(&in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.ID != 0 {
		old, err := s.Store.AlertRule(r.Context(), in.ID)
		if err != nil {
			writeError(w, http.StatusNotFound, "rule not found")
			return
		}
		in.Builtin, in.CreatedAt = old.Builtin, old.CreatedAt
	} else {
		in.Builtin = ""
	}
	saved, err := s.Store.SaveAlertRule(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save rule")
		return
	}
	s.audit(r, "rule.save", saved.Name, fmt.Sprintf("%s %s %s %g", saved.Scope, saved.Metric, saved.Operator, saved.Threshold), true)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteAlertRule(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	ctx := r.Context()
	rule, err := s.Store.AlertRule(ctx, id)
	if err != nil {
		writeError(w, http.StatusNotFound, "rule not found")
		return
	}
	// Resolve its alerts first: once the rule is gone they lose their key.
	firing, _ := s.Store.FiringAlerts(ctx)
	for _, a := range firing {
		if a.RuleID == id {
			_ = s.Incidents.Resolve(ctx, incidents.Key(a.RuleID, a.Subject), incidents.Recovery{Text: "Rule deleted: " + a.Text})
		}
	}
	if err := s.Store.DeleteAlertRule(ctx, id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete rule")
		return
	}
	s.audit(r, "rule.delete", rule.Name, "", true)
	w.WriteHeader(http.StatusNoContent)
}

// Silences and quiet hours.

func (s *Server) listSilences(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Silences(r.Context(), time.Now().UnixMilli())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load silences")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"silences": list, "quietHours": incidents.LoadQuietHours(r.Context(), s.Store)})
}

func (s *Server) addSilence(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SystemID      string `json:"systemId"`
		ContainerName string `json:"containerName"`
		MonitorID     int64  `json:"monitorId"`
		RuleID        int64  `json:"ruleId"`
		Minutes       int    `json:"minutes"`
		Reason        string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Minutes <= 0 || in.Minutes > 30*24*60 {
		writeError(w, http.StatusBadRequest, "silence for 1 minute to 30 days")
		return
	}
	if in.SystemID == "" && in.MonitorID == 0 && in.RuleID == 0 {
		writeError(w, http.StatusBadRequest, "pick a server, monitor or rule to silence")
		return
	}
	if len(in.Reason) > 500 {
		writeError(w, http.StatusBadRequest, "reason is too long")
		return
	}
	u, _ := currentUser(r)
	now := time.Now()
	saved, err := s.Store.AddSilence(r.Context(), store.Silence{SystemID: in.SystemID, ContainerName: strings.TrimSpace(in.ContainerName),
		MonitorID: in.MonitorID, RuleID: in.RuleID, StartsAt: now.UnixMilli(), EndsAt: now.Add(time.Duration(in.Minutes) * time.Minute).UnixMilli(),
		Reason: strings.TrimSpace(in.Reason), CreatedBy: u.Label()})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save silence")
		return
	}
	s.audit(r, "silence.add", silenceTarget(saved), saved.Reason, true)
	writeJSON(w, http.StatusOK, saved)
}

func silenceTarget(x store.Silence) string {
	var p []string
	if x.SystemID != "" {
		p = append(p, "system "+x.SystemID)
	}
	if x.ContainerName != "" {
		p = append(p, "container "+x.ContainerName)
	}
	if x.MonitorID != 0 {
		p = append(p, "monitor "+strconv.FormatInt(x.MonitorID, 10))
	}
	if x.RuleID != 0 {
		p = append(p, "rule "+strconv.FormatInt(x.RuleID, 10))
	}
	return strings.Join(p, ", ")
}

func (s *Server) endSilence(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.Store.EndSilence(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "silence not found")
		return
	}
	s.audit(r, "silence.end", strconv.FormatInt(id, 10), "", true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putQuietHours(w http.ResponseWriter, r *http.Request) {
	var in incidents.QuietHours
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := incidents.SaveQuietHours(r.Context(), s.Store, in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "quiet_hours.save", fmt.Sprintf("%v %s–%s %s", in.Enabled, in.From, in.To, in.TZ), "", true)
	writeJSON(w, http.StatusOK, incidents.LoadQuietHours(r.Context(), s.Store))
}
