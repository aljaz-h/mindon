package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// SystemView is a system with its latest live state.
type SystemView struct {
	store.System
	HostTS     int64                  `json:"hostTs"`
	Host       any                    `json:"host"`
	Containers ingest.ContainerCounts `json:"containers"`
}

func (s *Server) systemViews(r *http.Request) ([]SystemView, error) {
	systems, err := s.Store.Systems(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]SystemView, 0, len(systems))
	for _, sys := range systems {
		out = append(out, s.systemView(sys))
	}
	return out, nil
}

func (s *Server) systemView(sys store.System) SystemView {
	sn := s.Ingest.Snapshot(sys.ID)
	v := SystemView{System: sys, HostTS: sn.HostTS, Containers: sn.Counts()}
	if sn.Host != nil {
		v.Host = sn.Host
	}
	return v
}

type overviewResponse struct {
	Systems []SystemView  `json:"systems"`
	Events  []store.Event `json:"events"`
	// Incidents are the unresolved ones, for the red banner.
	Incidents []incidentRow `json:"incidents"`
	Totals    struct {
		Servers    int                    `json:"servers"`
		Online     int                    `json:"online"`
		Pending    int                    `json:"pending"`
		Containers ingest.ContainerCounts `json:"containers"`
	} `json:"totals"`
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	views, err := s.systemViews(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load systems")
		return
	}
	var resp overviewResponse
	resp.Systems = views
	for _, v := range views {
		switch v.Status {
		case "pending":
			resp.Totals.Pending++
			continue
		case "online":
			resp.Totals.Online++
		}
		resp.Totals.Servers++
		c := &resp.Totals.Containers
		c.Total += v.Containers.Total
		c.Running += v.Containers.Running
		c.Stopped += v.Containers.Stopped
		c.Restarting += v.Containers.Restarting
		c.Unhealthy += v.Containers.Unhealthy
	}
	resp.Incidents = s.openIncidentRows(r.Context())
	resp.Events, err = s.Store.RecentEvents(r.Context(), "", 8)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load events")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) listSystems(w http.ResponseWriter, r *http.Request) {
	views, err := s.systemViews(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load systems")
		return
	}
	writeJSON(w, http.StatusOK, views)
}

type systemDetail struct {
	SystemView
	Disks          []store.Disk           `json:"disks"`
	ContainerList  []ingest.LiveContainer `json:"containerList"`
	Events         []store.Event          `json:"events"`
	AgentConnected bool                   `json:"agentConnected"`
	// LogOverrides maps container names to their log storage override.
	LogOverrides map[string]string `json:"logOverrides"`
}

func (s *Server) getSystem(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sys, err := s.Store.System(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "system not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load system")
		return
	}
	d := systemDetail{SystemView: s.systemView(sys), AgentConnected: sys.IsLocal || s.Gateway.Connected(id)}
	if d.Disks, err = s.Store.Disks(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not load disks")
		return
	}
	if d.ContainerList, err = s.liveContainers(r, id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not load containers")
		return
	}
	if d.Events, err = s.Store.RecentEvents(r.Context(), id, 20); err != nil {
		writeError(w, http.StatusInternalServerError, "could not load events")
		return
	}
	overrides, err := s.Store.LogStorageOverrides(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load settings")
		return
	}
	d.LogOverrides = overrides[id]
	if d.LogOverrides == nil {
		d.LogOverrides = map[string]string{}
	}
	writeJSON(w, http.StatusOK, d)
}

// liveContainers returns the latest sample when there is one, else the stored
// containers without usage (e.g. right after a hub restart).
func (s *Server) liveContainers(r *http.Request, systemID string) ([]ingest.LiveContainer, error) {
	if sn := s.Ingest.Snapshot(systemID); sn.ContainersTS > 0 {
		return sn.Containers, nil
	}
	stored, err := s.Store.Containers(r.Context(), systemID)
	if err != nil {
		return nil, err
	}
	out := make([]ingest.LiveContainer, 0, len(stored))
	for _, c := range stored {
		lc := ingest.LiveContainer{ID: c.ID}
		lc.DockerID, lc.Name, lc.Image, lc.State, lc.Status, lc.Health = c.DockerID, c.Name, c.Image, c.State, c.Status, c.Health
		lc.RestartCount, lc.Created, lc.StartedAt, lc.Labels, lc.Ports = c.RestartCount, c.Created, c.StartedAt, c.Labels, c.Ports
		out = append(out, lc)
	}
	return out, nil
}

type containerRow struct {
	ingest.LiveContainer
	SystemID   string `json:"systemId"`
	SystemName string `json:"systemName"`
	// UpdatedAt is when the server last sent its containers (unix ms), 0
	// when the hub has had no sample since it started.
	UpdatedAt int64 `json:"updatedAt"`
}

func (s *Server) listContainers(w http.ResponseWriter, r *http.Request) {
	systems, err := s.Store.Systems(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load systems")
		return
	}
	out := []containerRow{}
	for _, sys := range systems {
		list, err := s.liveContainers(r, sys.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not load containers")
			return
		}
		at := s.Ingest.Snapshot(sys.ID).ContainersTS
		for _, c := range list {
			out = append(out, containerRow{LiveContainer: c, SystemID: sys.ID, SystemName: sys.Name, UpdatedAt: at})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func parseRange(r *http.Request) (store.Range, bool) {
	name := r.URL.Query().Get("range")
	if name == "" {
		name = "24h"
	}
	rg, ok := store.Ranges[name]
	return rg, ok
}

func (s *Server) systemMetrics(w http.ResponseWriter, r *http.Request) {
	rg, ok := parseRange(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "range must be one of 1h, 12h, 24h, 7d, 30d")
		return
	}
	series, err := s.Store.HostSeries(r.Context(), chi.URLParam(r, "id"), rg, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load metrics")
		return
	}
	writeJSON(w, http.StatusOK, series)
}

// systemContainerMetrics is every container's CPU and memory on one server,
// for the stacked charts on the server page.
func (s *Server) systemContainerMetrics(w http.ResponseWriter, r *http.Request) {
	rg, ok := parseRange(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "range must be one of 1h, 12h, 24h, 7d, 30d")
		return
	}
	series, err := s.Store.SystemContainerSeries(r.Context(), chi.URLParam(r, "id"), rg, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load metrics")
		return
	}
	writeJSON(w, http.StatusOK, series)
}

// detailGroups maps a detail chart group to the key prefixes it reads.
var detailGroups = map[string][]string{
	"cpu":  {"cpu|", "core|"},
	"disk": {"disk|"},
	"fs":   {"fs|"},
	"net":  {"net|"},
	"gpu":  {"gpu|"},
}

// systemDetail returns the finer series behind a server's detail charts.
// GET /api/systems/{id}/detail?group=cpu|disk|fs|net|gpu&range=1h
func (s *Server) systemDetail(w http.ResponseWriter, r *http.Request) {
	rg, ok := parseRange(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "range must be one of 1h, 12h, 24h, 7d, 30d")
		return
	}
	prefixes, ok := detailGroups[r.URL.Query().Get("group")]
	if !ok {
		writeError(w, http.StatusBadRequest, "group must be cpu, disk, fs, net or gpu")
		return
	}
	id := chi.URLParam(r, "id")
	now := time.Now()
	var parts []store.DetailSeries
	seen := map[int64]bool{}
	for _, p := range prefixes {
		part, err := s.Store.DetailSeries(r.Context(), id, p, rg, now)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not load metrics")
			return
		}
		parts = append(parts, part)
		for _, t := range part.TS {
			seen[t] = true
		}
	}
	ts := make([]int64, 0, len(seen))
	for t := range seen {
		ts = append(ts, t)
	}
	slices.Sort(ts)
	out := store.DetailSeries{TS: ts, Series: map[string][]*float64{}}
	for _, part := range parts {
		for k, v := range alignDetail(part, ts).Series {
			out.Series[k] = v
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// alignDetail moves series onto another time axis, leaving gaps where a
// bucket has no value.
func alignDetail(d store.DetailSeries, ts []int64) store.DetailSeries {
	at := make(map[int64]int, len(d.TS))
	for i, t := range d.TS {
		at[t] = i
	}
	out := store.DetailSeries{TS: ts, Series: map[string][]*float64{}}
	for k, vals := range d.Series {
		nv := make([]*float64, len(ts))
		for i, t := range ts {
			if j, ok := at[t]; ok {
				nv[i] = vals[j]
			}
		}
		out.Series[k] = nv
	}
	return out
}

func (s *Server) containerMetrics(w http.ResponseWriter, r *http.Request) {
	rg, ok := parseRange(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "range must be one of 1h, 12h, 24h, 7d, 30d")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad container id")
		return
	}
	series, err := s.Store.ContainerSeries(r.Context(), id, rg, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load metrics")
		return
	}
	writeJSON(w, http.StatusOK, series)
}

type systemInput struct {
	Name string `json:"name"`
	Tags string `json:"tags"`
}

func (in *systemInput) clean() string {
	in.Name = strings.TrimSpace(in.Name)
	in.Tags = normalizeTags(in.Tags)
	if in.Name == "" {
		return "give the server a name"
	}
	if len(in.Name) > 64 {
		return "keep the name under 64 characters"
	}
	return ""
}

func normalizeTags(s string) string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.Split(s, ",") {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" && !seen[t] && len(out) < 10 {
			seen[t] = true
			out = append(out, t)
		}
	}
	return strings.Join(out, ", ")
}

func (s *Server) updateSystem(w http.ResponseWriter, r *http.Request) {
	var in systemInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if msg := in.clean(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.Store.RenameSystem(r.Context(), id, in.Name, in.Tags); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "system not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not update system")
		return
	}
	sys, _ := s.Store.System(r.Context(), id)
	s.Live.Publish("", "system.update", sys)
	writeJSON(w, http.StatusOK, sys)
}

// deleteSystem removes a system, revoking its agent key and closing its
// connection. The local system cannot be deleted.
func (s *Server) deleteSystem(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sys, err := s.Store.System(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "system not found")
		return
	}
	if sys.IsLocal {
		writeError(w, http.StatusBadRequest, "the hub's own system cannot be removed; set MINDON_LOCAL_AGENT=false instead")
		return
	}
	if err := s.Store.DeleteSystem(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete system")
		return
	}
	s.Gateway.Disconnect(id)
	s.Ingest.Forget(id)
	s.Live.Publish("", "system.delete", map[string]string{"id": id})
	w.WriteHeader(http.StatusNoContent)
}
