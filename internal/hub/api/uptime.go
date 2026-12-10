package api

import (
	"encoding/json"
	"html"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Notification channels.

type channelView struct {
	store.Channel
	// Config is shown to admins with secrets masked; nil for others.
	Config json.RawMessage `json:"config,omitempty"`
	Error  string          `json:"error,omitempty"`
}

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Channels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load channels")
		return
	}
	u, _ := currentUser(r)
	out := make([]channelView, 0, len(list))
	for _, c := range list {
		v := channelView{Channel: c}
		if u.Role == "admin" {
			cfg, err := s.Notifier.Open(c)
			if err != nil {
				v.Error = err.Error()
			} else {
				raw, _ := json.Marshal(cfg)
				v.Config = maskJSON(raw, notify.SecretFields)
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

type channelInput struct {
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Config    json.RawMessage `json:"config"`
	Enabled   *bool           `json:"enabled"`
	IsDefault bool            `json:"isDefault"`
}

// channelConfig decodes the input, restoring masked secrets from the stored
// channel when editing.
func (s *Server) channelConfig(r *http.Request, in channelInput) (notify.Config, *store.Channel, string) {
	var old *store.Channel
	raw := in.Config
	if id, ok := idParam(r, "id"); ok {
		c, err := s.Store.Channel(r.Context(), id)
		if err != nil {
			return notify.Config{}, nil, "channel not found"
		}
		old = &c
		if prev, err := s.Notifier.Open(c); err == nil {
			prevRaw, _ := json.Marshal(prev)
			raw = unmaskJSON(raw, prevRaw, notify.SecretFields)
		}
	}
	var cfg notify.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, old, "invalid settings"
	}
	if !slices.Contains(notify.Types, in.Type) {
		return cfg, old, "unknown channel type"
	}
	if err := cfg.Validate(in.Type); err != nil {
		return cfg, old, err.Error()
	}
	return cfg, old, ""
}

func (s *Server) saveChannel(w http.ResponseWriter, r *http.Request) {
	var in channelInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		writeError(w, http.StatusBadRequest, "name must be 1–80 characters")
		return
	}
	cfg, old, msg := s.channelConfig(r, in)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	enc, err := s.Notifier.Seal(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encrypt settings")
		return
	}
	c := store.Channel{Name: in.Name, Type: in.Type, ConfigEnc: enc, Enabled: in.Enabled == nil || *in.Enabled, IsDefault: in.IsDefault}
	if old != nil {
		c.ID = old.ID
	}
	saved, err := s.Store.SaveChannel(r.Context(), c)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not save channel")
		return
	}
	s.audit(r, "channel.save", saved.Name, saved.Type, true)
	writeJSON(w, http.StatusOK, channelView{Channel: saved})
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r, "id")
	c, err := s.Store.Channel(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "channel not found")
		return
	}
	if err := s.Store.DeleteChannel(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete channel")
		return
	}
	s.audit(r, "channel.delete", c.Name, c.Type, true)
	w.WriteHeader(http.StatusNoContent)
}

// testChannel sends a test message with the (possibly unsaved) settings.
func (s *Server) testChannel(w http.ResponseWriter, r *http.Request) {
	var in channelInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, old, msg := s.channelConfig(r, in)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	err := s.Notifier.Test(r.Context(), in.Type, cfg, s.hubURL(r))
	rec := store.Notification{Channel: strings.TrimSpace(in.Name), Kind: "test", Title: "Test notification", OK: err == nil}
	if old != nil {
		rec.ChannelID = old.ID
	}
	if err != nil {
		rec.Error = err.Error()
	}
	_ = s.Store.AddNotification(r.Context(), rec)
	s.audit(r, "channel.test", in.Name, in.Type, err == nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Suggestions: monitors worth adding, read from running containers.

type suggestion struct {
	Key           string          `json:"key"`
	Name          string          `json:"name"`
	Type          string          `json:"type"`
	Config        json.RawMessage `json:"config"`
	SystemID      string          `json:"systemId"`
	SystemName    string          `json:"systemName"`
	ContainerName string          `json:"containerName"`
	Reason        string          `json:"reason"`
}

var hostRule = regexp.MustCompile("Host\\(([^)]*)\\)")
var quoted = regexp.MustCompile("[`\"']([^`\"']+)[`\"']")

// labelHosts returns the public URLs Traefik and Caddy labels route to the
// container, with the label that named each.
func labelHosts(labels map[string]string) (urls []string, sources []string) {
	seen := map[string]bool{}
	add := func(u, src string) {
		if !seen[u] {
			seen[u] = true
			urls = append(urls, u)
			sources = append(sources, src)
		}
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := labels[k]
		switch {
		case strings.HasPrefix(k, "traefik.http.routers.") && strings.HasSuffix(k, ".rule"):
			router := strings.TrimSuffix(strings.TrimPrefix(k, "traefik.http.routers."), ".rule")
			scheme := "http"
			p := "traefik.http.routers." + router + "."
			ep := strings.ToLower(labels[p+"entrypoints"])
			if labels[p+"tls"] == "true" || labels[p+"tls.certresolver"] != "" || strings.Contains(ep, "secure") || strings.Contains(ep, "https") || strings.Contains(ep, "443") {
				scheme = "https"
			}
			for _, m := range hostRule.FindAllStringSubmatch(v, -1) {
				for _, h := range quoted.FindAllStringSubmatch(m[1], -1) {
					add(scheme+"://"+h[1], "Traefik rule")
				}
			}
		case k == "caddy" || (strings.HasPrefix(k, "caddy_") && !strings.Contains(k, ".")):
			for _, h := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
				if strings.Contains(h, "{{") || strings.HasPrefix(h, ":") {
					continue
				}
				if !strings.HasPrefix(h, "http://") && !strings.HasPrefix(h, "https://") {
					h = "https://" + h
				}
				add(strings.TrimRight(h, "/"), "Caddy label")
			}
		}
	}
	return urls, sources
}

func (s *Server) monitorSuggestions(w http.ResponseWriter, r *http.Request) {
	systems, err := s.Store.Systems(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load servers")
		return
	}
	monitors, err := s.Store.Monitors(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load monitors")
		return
	}
	have := map[string]bool{}
	for _, m := range monitors {
		if cfg, err := monitor.ParseConfig(m.Type, m.Config); err == nil {
			have[m.Type+" "+strings.TrimRight(cfg.URL, "/")] = true
		}
		have["docker "+m.SystemID+"/"+m.ContainerName] = true
	}
	out := []suggestion{}
	for _, sys := range systems {
		for _, c := range s.Ingest.Snapshot(sys.ID).Containers {
			if c.State != "running" {
				continue
			}
			for _, wu := range containerURLs(sys, c.Labels, c.Ports) {
				if have["http "+wu.URL] {
					continue
				}
				cfg, _ := json.Marshal(monitor.Config{URL: wu.URL, IgnoreTLS: wu.Insecure})
				name := c.Name
				if wu.FromLabel {
					name = strings.TrimPrefix(strings.TrimPrefix(wu.URL, "https://"), "http://")
				}
				out = append(out, suggestion{Key: "http " + wu.URL, Name: name, Type: "http", Config: cfg, SystemID: sys.ID, SystemName: sys.Name,
					ContainerName: c.Name, Reason: wu.Why(c.Name)})
				have["http "+wu.URL] = true
			}
			if c.Health != "" && !have["docker "+sys.ID+"/"+c.Name] {
				cfg, _ := json.Marshal(monitor.Config{RequireHealthy: true})
				out = append(out, suggestion{Key: "docker " + sys.ID + "/" + c.Name, Name: c.Name + " healthy", Type: "docker", Config: cfg,
					SystemID: sys.ID, SystemName: sys.Name, ContainerName: c.Name, Reason: c.Name + " has a health check"})
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// webURL is an address a container serves, and why we think so.
type webURL struct {
	URL       string
	Reason    string
	Insecure  bool // https on a raw port: likely a self-signed certificate
	FromLabel bool // from a reverse proxy label, so a real host name
}

// Why says where the address came from: "Traefik rule on blog",
// "port 8080 published by blog".
func (w webURL) Why(container string) string {
	if w.FromLabel {
		return w.Reason + " on " + container
	}
	return w.Reason + " by " + container
}

// containerURLs guesses the web addresses of a container: reverse proxy
// labels (Traefik, Caddy) first; otherwise published web ports on the
// server's address.
func containerURLs(sys store.System, labels map[string]string, ports []string) []webURL {
	var out []webURL
	urls, sources := labelHosts(labels)
	for i, u := range urls {
		out = append(out, webURL{URL: u, Reason: sources[i], FromLabel: true})
	}
	if len(out) > 0 || sys.IP == "" {
		return out
	}
	for _, p := range ports {
		pub, rest, _ := strings.Cut(p, ":")
		if !strings.HasSuffix(rest, "/tcp") {
			continue
		}
		port, err := strconv.Atoi(pub)
		if err != nil || !webPort(strings.TrimSuffix(rest, "/tcp")) {
			continue
		}
		scheme := "http"
		if port == 443 || port == 8443 {
			scheme = "https"
		}
		out = append(out, webURL{URL: scheme + "://" + net.JoinHostPort(sys.IP, pub), Reason: "port " + pub + " published", Insecure: scheme == "https"})
	}
	return out
}

// webPort guesses whether a container port speaks HTTP: common web ports,
// skipping databases and other well-known non-HTTP services.
func webPort(private string) bool {
	switch private {
	case "22", "25", "53", "110", "143", "389", "445", "465", "587", "993", "995", "1433", "1883", "1521", "2049", "3306",
		"5432", "5672", "6379", "6881", "8883", "9092", "11211", "27017":
		return false
	}
	return true
}

// Status pages.

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
var domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func (s *Server) listStatusPages(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.StatusPages(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load status pages")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) getStatusPage(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r, "id")
	p, err := s.Store.StatusPage(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "status page not found")
		return
	}
	incidents, _ := s.Store.StatusIncidents(r.Context(), id, 0)
	writeJSON(w, http.StatusOK, map[string]any{"page": p, "incidents": incidents})
}

func (s *Server) saveStatusPage(w http.ResponseWriter, r *http.Request) {
	var in store.StatusPage
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.ID, _ = idParam(r, "id")
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	in.Title = strings.TrimSpace(in.Title)
	in.CustomDomain = strings.ToLower(strings.TrimSpace(in.CustomDomain))
	if in.Theme == "" {
		in.Theme = "auto"
	}
	switch {
	case !slugRe.MatchString(in.Slug):
		writeError(w, http.StatusBadRequest, "the address may use lowercase letters, digits and dashes")
		return
	case in.Title == "" || len(in.Title) > 100:
		writeError(w, http.StatusBadRequest, "title must be 1–100 characters")
		return
	case len(in.Description) > 2000:
		writeError(w, http.StatusBadRequest, "description is too long")
		return
	case in.Theme != "auto" && in.Theme != "light" && in.Theme != "dark":
		writeError(w, http.StatusBadRequest, "theme must be auto, light or dark")
		return
	case in.CustomDomain != "" && !domainRe.MatchString(in.CustomDomain):
		writeError(w, http.StatusBadRequest, "custom domain must be a host name like status.example.com")
		return
	case len(in.Groups) > 20:
		writeError(w, http.StatusBadRequest, "at most 20 groups")
		return
	}
	for i := range in.Groups {
		in.Groups[i].Name = strings.TrimSpace(in.Groups[i].Name)
		if len(in.Groups[i].Name) > 80 || len(in.Groups[i].Monitors) > 100 {
			writeError(w, http.StatusBadRequest, "group name or monitor list too long")
			return
		}
	}
	saved, err := s.Store.SaveStatusPage(r.Context(), in)
	switch {
	case store.IsNotFound(err):
		writeError(w, http.StatusNotFound, "status page not found")
		return
	case err != nil && strings.Contains(err.Error(), "UNIQUE"):
		writeError(w, http.StatusConflict, "another status page already uses that address or domain")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not save status page")
		return
	}
	s.audit(r, "status_page.save", saved.Slug, "", true)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteStatusPage(w http.ResponseWriter, r *http.Request) {
	id, _ := idParam(r, "id")
	p, err := s.Store.StatusPage(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "status page not found")
		return
	}
	if err := s.Store.DeleteStatusPage(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete status page")
		return
	}
	s.audit(r, "status_page.delete", p.Slug, "", true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) saveStatusIncident(w http.ResponseWriter, r *http.Request) {
	var in store.StatusIncident
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.PageID, _ = idParam(r, "id")
	in.ID, _ = idParam(r, "iid")
	in.Title = strings.TrimSpace(in.Title)
	if in.Status == "" {
		in.Status = "investigating"
	}
	switch {
	case in.Title == "" || len(in.Title) > 200:
		writeError(w, http.StatusBadRequest, "title must be 1–200 characters")
		return
	case len(in.Body) > 10000:
		writeError(w, http.StatusBadRequest, "message is too long")
		return
	case !slices.Contains([]string{"investigating", "identified", "monitoring", "resolved"}, in.Status):
		writeError(w, http.StatusBadRequest, "unknown incident status")
		return
	}
	if _, err := s.Store.StatusPage(r.Context(), in.PageID); err != nil {
		writeError(w, http.StatusNotFound, "status page not found")
		return
	}
	saved, err := s.Store.SaveStatusIncident(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusNotFound, "incident not found")
		return
	}
	s.audit(r, "status_incident.save", saved.Title, saved.Status, true)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteStatusIncident(w http.ResponseWriter, r *http.Request) {
	pid, _ := idParam(r, "id")
	iid, _ := idParam(r, "iid")
	if err := s.Store.DeleteStatusIncident(r.Context(), pid, iid); err != nil {
		writeError(w, http.StatusNotFound, "incident not found")
		return
	}
	s.audit(r, "status_incident.delete", strconv.FormatInt(iid, 10), "", true)
	w.WriteHeader(http.StatusNoContent)
}

// Public status pages: no sign-in, no targets or error messages, only names,
// states and history.

type publicMonitor struct {
	ID        int64          `json:"id"`
	Name      string         `json:"name"`
	Status    string         `json:"status"`
	Uptime90d *float64       `json:"uptime90d"`
	Bars      []store.DayBar `json:"bars"`
}

type publicGroup struct {
	Name     string          `json:"name"`
	Monitors []publicMonitor `json:"monitors"`
}

type publicPage struct {
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Theme       string                 `json:"theme"`
	Overall     string                 `json:"overall"` // operational, degraded, outage, maintenance
	Groups      []publicGroup          `json:"groups"`
	Incidents   []store.StatusIncident `json:"incidents"`
	UpdatedAt   int64                  `json:"updatedAt"`
}

func (s *Server) publicStatusBySlug(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.StatusPageBySlug(r.Context(), chi.URLParam(r, "slug"))
	_, signedIn := currentUser(r)
	if err != nil || (!p.Published && !signedIn) {
		writeError(w, http.StatusNotFound, "status page not found")
		return
	}
	s.writePublicStatus(w, r, p)
}

func (s *Server) publicStatusByDomain(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.StatusPageByDomain(r.Context(), requestHost(r))
	if err != nil {
		writeError(w, http.StatusNotFound, "status page not found")
		return
	}
	s.writePublicStatus(w, r, p)
}

func requestHost(r *http.Request) string {
	host := r.Host
	if fh := r.Header.Get("X-Forwarded-Host"); fh != "" {
		host = strings.TrimSpace(strings.Split(fh, ",")[0])
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(host)
}

func (s *Server) writePublicStatus(w http.ResponseWriter, r *http.Request, p store.StatusPage) {
	ctx := r.Context()
	monitors, err := s.Store.Monitors(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load status")
		return
	}
	byID := map[int64]store.Monitor{}
	for _, m := range monitors {
		byID[m.ID] = m
	}
	var ids []int64
	for _, g := range p.Groups {
		for _, id := range g.Monitors {
			if _, ok := byID[id]; ok {
				ids = append(ids, id)
			}
		}
	}
	now := time.Now()
	bars, err := s.Store.DailyBars(ctx, ids, 90, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load history")
		return
	}
	out := publicPage{Title: p.Title, Description: p.Description, Theme: p.Theme, Groups: []publicGroup{}, UpdatedAt: now.UnixMilli()}
	down, maint, total := 0, 0, 0
	for _, g := range p.Groups {
		pg := publicGroup{Name: g.Name, Monitors: []publicMonitor{}}
		for _, id := range g.Monitors {
			m, ok := byID[id]
			if !ok {
				continue
			}
			var up, dn int64
			for _, b := range bars[id] {
				up += b.Up
				dn += b.Down
			}
			pm := publicMonitor{ID: id, Name: m.Name, Status: m.Status, Bars: bars[id]}
			if up+dn > 0 {
				v := float64(up) / float64(up+dn) * 100
				pm.Uptime90d = &v
			}
			pg.Monitors = append(pg.Monitors, pm)
			total++
			switch m.Status {
			case store.MonitorDown:
				down++
			case store.MonitorMaintenance:
				maint++
			}
		}
		out.Groups = append(out.Groups, pg)
	}
	switch {
	case down > 0 && down == total:
		out.Overall = "outage"
	case down > 0:
		out.Overall = "degraded"
	case maint > 0:
		out.Overall = "maintenance"
	default:
		out.Overall = "operational"
	}
	out.Incidents, _ = s.Store.StatusIncidents(ctx, p.ID, now.Add(-30*24*time.Hour).UnixMilli())
	if out.Incidents == nil {
		out.Incidents = []store.StatusIncident{}
	}
	w.Header().Set("Cache-Control", "public, max-age=30")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// statusMeta marks index.html for a custom-domain status page, so the app
// renders only that page.
func statusMeta(slug string) string {
	return `<meta name="mindon-status" content="` + html.EscapeString(slug) + `">`
}
