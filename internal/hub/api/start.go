package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/favicon"
	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// startSettings are stored in kv "start".
type startSettings struct {
	// Public shows the start page without sign-in at /home, and on Domain.
	Public bool   `json:"public"`
	Domain string `json:"domain"`
	Title  string `json:"title"`
}

const startKV = "start"

func (s *Server) startSettings(ctx context.Context) startSettings {
	set := startSettings{Title: "Home"}
	if raw, err := s.Store.GetKV(ctx, startKV); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &set)
	}
	return set
}

// startPage is everything the start page shows; live status comes from the
// queries the app already keeps (monitors, containers, incidents).
type startPage struct {
	Settings startSettings      `json:"settings"`
	Groups   []store.StartGroup `json:"groups"`
	Tiles    []store.StartTile  `json:"tiles"`
}

func (s *Server) getStart(w http.ResponseWriter, r *http.Request) {
	groups, err := s.Store.StartGroups(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load the start page")
		return
	}
	tiles, err := s.Store.StartTiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load the start page")
		return
	}
	writeJSON(w, http.StatusOK, startPage{Settings: s.startSettings(r.Context()), Groups: groups, Tiles: tiles})
}

func (s *Server) putStartSettings(w http.ResponseWriter, r *http.Request) {
	var in startSettings
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Domain = strings.ToLower(strings.TrimSpace(in.Domain))
	if in.Title == "" {
		in.Title = "Home"
	}
	switch {
	case len(in.Title) > 60:
		writeError(w, http.StatusBadRequest, "title must be at most 60 characters")
		return
	case in.Domain != "" && !domainRe.MatchString(in.Domain):
		writeError(w, http.StatusBadRequest, "domain must be a host name like home.example.com")
		return
	case in.Domain != "" && !in.Public:
		writeError(w, http.StatusBadRequest, "a domain needs the public start page turned on")
		return
	}
	if in.Domain != "" {
		if _, err := s.Store.StatusPageByDomain(r.Context(), in.Domain); err == nil {
			writeError(w, http.StatusConflict, "a status page already uses "+in.Domain)
			return
		}
	}
	b, _ := json.Marshal(in)
	if err := s.Store.SetKV(r.Context(), startKV, string(b)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	s.audit(r, "start.settings", in.Domain, strconv.FormatBool(in.Public), true)
	s.Live.Publish("", "start.changed", nil)
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) saveStartGroup(w http.ResponseWriter, r *http.Request) {
	var in store.StartGroup
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.ID, _ = idParam(r, "id")
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 60 {
		writeError(w, http.StatusBadRequest, "group name must be 1–60 characters")
		return
	}
	saved, err := s.Store.SaveStartGroup(r.Context(), in)
	if store.IsNotFound(err) {
		writeError(w, http.StatusNotFound, "group not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the group")
		return
	}
	s.Live.Publish("", "start.changed", nil)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteStartGroup(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r, "id")
	if err := s.Store.DeleteStartGroup(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "group not found")
		return
	}
	s.Live.Publish("", "start.changed", nil)
	w.WriteHeader(http.StatusNoContent)
}

var iconRe = regexp.MustCompile(`^(|si:[a-z0-9]{1,60}|img:[0-9a-f]{64})$`)

// validTileURL accepts web addresses only, so a tile can't run script.
func validTileURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(raw) > 2000 {
		return "", false
	}
	return u.String(), true
}

func (s *Server) saveStartTile(w http.ResponseWriter, r *http.Request) {
	var in store.StartTile
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	in.ID, _ = idParam(r, "id")
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	u, ok := validTileURL(in.URL)
	switch {
	case in.Name == "" || len(in.Name) > 80:
		writeError(w, http.StatusBadRequest, "name must be 1–80 characters")
		return
	case !ok:
		writeError(w, http.StatusBadRequest, "address must start with http:// or https://")
		return
	case len(in.Description) > 200:
		writeError(w, http.StatusBadRequest, "description must be at most 200 characters")
		return
	case !iconRe.MatchString(in.Icon):
		writeError(w, http.StatusBadRequest, "unknown icon")
		return
	}
	in.URL = u
	if strings.HasPrefix(in.Icon, "img:") {
		if _, err := s.Store.StartIcon(ctx, in.Icon[4:]); err != nil {
			writeError(w, http.StatusBadRequest, "icon not found: upload it again")
			return
		}
	}
	if in.GroupID != 0 {
		if !s.startGroupExists(ctx, in.GroupID) {
			writeError(w, http.StatusBadRequest, "group not found")
			return
		}
	}
	if in.SystemID != "" {
		if _, err := s.Store.System(ctx, in.SystemID); err != nil {
			writeError(w, http.StatusBadRequest, "server not found")
			return
		}
	} else {
		in.ContainerName = ""
	}
	if in.MonitorID != 0 {
		if _, err := s.Store.Monitor(ctx, in.MonitorID); err != nil {
			writeError(w, http.StatusBadRequest, "monitor not found")
			return
		}
	}
	saved, err := s.Store.SaveStartTile(ctx, in)
	if store.IsNotFound(err) {
		writeError(w, http.StatusNotFound, "tile not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the tile")
		return
	}
	s.audit(r, "start.tile.save", saved.Name, saved.URL, true)
	s.Live.Publish("", "start.changed", nil)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) startGroupExists(ctx context.Context, id int64) bool {
	groups, err := s.Store.StartGroups(ctx)
	if err != nil {
		return false
	}
	for _, g := range groups {
		if g.ID == id {
			return true
		}
	}
	return false
}

func (s *Server) deleteStartTile(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r, "id")
	t, err := s.Store.StartTile(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "tile not found")
		return
	}
	if err := s.Store.DeleteStartTile(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "tile not found")
		return
	}
	s.audit(r, "start.tile.delete", t.Name, t.URL, true)
	s.Live.Publish("", "start.changed", nil)
	w.WriteHeader(http.StatusNoContent)
}

type startLayout struct {
	Groups []int64           `json:"groups"`
	Tiles  []store.TilePlace `json:"tiles"`
}

func (s *Server) putStartLayout(w http.ResponseWriter, r *http.Request) {
	var in startLayout
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(in.Groups) > 200 || len(in.Tiles) > 2000 {
		writeError(w, http.StatusBadRequest, "too many items")
		return
	}
	if err := s.Store.SaveStartLayout(r.Context(), in.Groups, in.Tiles); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the order")
		return
	}
	s.Live.Publish("", "start.changed", nil)
	w.WriteHeader(http.StatusNoContent)
}

// tileSuggestion is a service found on a container, ready to add.
type tileSuggestion struct {
	Key           string `json:"key"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	Description   string `json:"description"`
	Group         string `json:"group"`
	IconHint      string `json:"iconHint"` // homepage.icon label or image name, matched to bundled icons by the app
	Image         string `json:"image"`
	SystemID      string `json:"systemId"`
	SystemName    string `json:"systemName"`
	ContainerName string `json:"containerName"`
	MonitorID     int64  `json:"monitorId"`
	Reason        string `json:"reason"`
}

// startSuggestions offers tiles for running containers that serve a web
// app: Homepage's own labels (homepage.name, .href, .description, .icon,
// .group) first, then reverse proxy labels and published ports.
func (s *Server) startSuggestions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	systems, err := s.Store.Systems(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load servers")
		return
	}
	tiles, _ := s.Store.StartTiles(ctx)
	monitors, _ := s.Store.Monitors(ctx)
	have := map[string]bool{}
	for _, t := range tiles {
		have["url "+strings.TrimRight(t.URL, "/")] = true
		if t.SystemID != "" && t.ContainerName != "" {
			have["ct "+t.SystemID+"/"+t.ContainerName] = true
		}
	}
	monitorFor := func(sysID, container, u string) int64 {
		var byContainer int64
		for _, m := range monitors {
			if cfg, err := monitor.ParseConfig(m.Type, m.Config); err == nil && cfg.URL != "" && strings.TrimRight(cfg.URL, "/") == strings.TrimRight(u, "/") {
				return m.ID
			}
			if m.SystemID == sysID && m.ContainerName == container && byContainer == 0 {
				byContainer = m.ID
			}
		}
		return byContainer
	}
	out := []tileSuggestion{}
	for _, sys := range systems {
		for _, c := range s.Ingest.Snapshot(sys.ID).Containers {
			if c.State != "running" || have["ct "+sys.ID+"/"+c.Name] {
				continue
			}
			sug := tileSuggestion{SystemID: sys.ID, SystemName: sys.Name, ContainerName: c.Name, Image: c.ImageRef,
				Name: prettyName(c.Labels["com.docker.compose.service"], c.Name)}
			if sug.Image == "" {
				sug.Image = c.Image
			}
			sug.IconHint = sug.Image
			if href, ok := validTileURL(c.Labels["homepage.href"]); ok {
				sug.URL, sug.Reason = href, "Homepage labels on "+c.Name
				if n := strings.TrimSpace(c.Labels["homepage.name"]); n != "" {
					sug.Name = n
				}
				sug.Description = strings.TrimSpace(c.Labels["homepage.description"])
				sug.Group = strings.TrimSpace(c.Labels["homepage.group"])
				if ic := c.Labels["homepage.icon"]; ic != "" {
					sug.IconHint = ic
				}
			} else {
				urls := containerURLs(sys, c.Labels, c.Ports)
				if len(urls) == 0 {
					continue
				}
				sug.URL, sug.Reason = urls[0].URL, urls[0].Why(c.Name)
			}
			key := "url " + strings.TrimRight(sug.URL, "/")
			if have[key] {
				continue
			}
			have[key] = true
			sug.Key = sys.ID + "/" + c.Name
			sug.MonitorID = monitorFor(sys.ID, c.Name, sug.URL)
			out = append(out, sug)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// prettyName turns "jellyfin" or "home-assistant" into "Jellyfin" and
// "Home Assistant".
func prettyName(service, container string) string {
	n := service
	if n == "" {
		n = container
	}
	words := strings.FieldsFunc(n, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	if len(words) == 0 {
		return container
	}
	return strings.Join(words, " ")
}

// iconResponse names a stored icon for a tile.
type iconResponse struct {
	Icon string `json:"icon"`
}

func (s *Server) uploadStartIcon(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Data string `json:"data"` // base64, optionally a data: URL
	}
	r.Body = http.MaxBytesReader(w, r.Body, favicon.MaxIcon*2)
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "the image must be at most 256 KB")
		return
	}
	if _, b64, ok := strings.Cut(in.Data, ";base64,"); ok {
		in.Data = b64
	}
	data, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil {
		writeError(w, http.StatusBadRequest, "the image data is not base64")
		return
	}
	s.storeIcon(w, r, data)
}

func (s *Server) fetchStartIcon(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL string `json:"url"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	ic, err := favicon.New().Fetch(ctx, strings.TrimSpace(in.URL))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	s.storeIcon(w, r, ic.Data)
}

func (s *Server) storeIcon(w http.ResponseWriter, r *http.Request, data []byte) {
	ic, err := favicon.Check(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Store.SaveStartIcon(r.Context(), store.StartIcon{ID: ic.ID, Mime: ic.Mime, Data: ic.Data}); err != nil {
		writeError(w, http.StatusInternalServerError, "could not store the icon")
		return
	}
	writeJSON(w, http.StatusOK, iconResponse{Icon: "img:" + ic.ID})
}

var iconIDRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// startIcon serves a stored icon. Ids are content hashes, so responses are
// immutable; the CSP keeps an SVG opened directly from running script.
func (s *Server) startIcon(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !iconIDRe.MatchString(id) {
		writeError(w, http.StatusNotFound, "icon not found")
		return
	}
	ic, err := s.Store.StartIcon(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "icon not found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", ic.Mime)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(ic.Data)
}

// publicTile is what anyone may see of a tile: no servers, containers or
// metrics, just whether it's up.
type publicTile struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	GroupID     int64  `json:"groupId"`
	Status      string `json:"status"` // up, down, ""
}

type publicStart struct {
	Title  string             `json:"title"`
	Groups []store.StartGroup `json:"groups"`
	Tiles  []publicTile       `json:"tiles"`
}

// publicStartPage serves the start page without sign-in, when turned on:
// at /home, or on its own domain.
func (s *Server) publicStartPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	set := s.startSettings(ctx)
	if !set.Public {
		writeError(w, http.StatusNotFound, "the start page is not public")
		return
	}
	groups, err := s.Store.StartGroups(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load the start page")
		return
	}
	tiles, err := s.Store.StartTiles(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load the start page")
		return
	}
	out := publicStart{Title: set.Title, Groups: []store.StartGroup{}, Tiles: []publicTile{}}
	used := map[int64]bool{}
	for _, t := range tiles {
		if !t.Public {
			continue
		}
		used[t.GroupID] = true
		out.Tiles = append(out.Tiles, publicTile{Name: t.Name, URL: t.URL, Description: t.Description, Icon: t.Icon, GroupID: t.GroupID,
			Status: s.tileStatus(ctx, t)})
	}
	for _, g := range groups {
		if used[g.ID] {
			out.Groups = append(out.Groups, g)
		}
	}
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, http.StatusOK, out)
}

// tileStatus: the linked monitor's state, else the linked container's.
func (s *Server) tileStatus(ctx context.Context, t store.StartTile) string {
	if t.MonitorID != 0 {
		if m, err := s.Store.Monitor(ctx, t.MonitorID); err == nil {
			switch m.Status {
			case "up", "maintenance":
				return "up"
			case "down":
				return "down"
			}
			return ""
		}
	}
	if t.SystemID != "" && t.ContainerName != "" {
		for _, c := range s.Ingest.Snapshot(t.SystemID).Containers {
			if c.Name == t.ContainerName {
				if c.State == "running" && c.Health != "unhealthy" {
					return "up"
				}
				return "down"
			}
		}
	}
	return ""
}

// startMeta marks index.html served on the start page's own domain.
func startMeta() string {
	return `<meta name="mindon-start" content="` + html.EscapeString("1") + `">`
}

// startDomain reports whether the request is for the public start page's
// own domain.
func (s *Server) startDomain(ctx context.Context, host string) bool {
	set := s.startSettings(ctx)
	return set.Public && set.Domain != "" && set.Domain == host
}
