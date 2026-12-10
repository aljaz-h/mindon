package api

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/aljaz-h/mindon/internal/hub/images"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// imageUpdatesResponse is the Updates page.
type imageUpdatesResponse struct {
	Running bool            `json:"running"`
	LastRun int64           `json:"lastRun"`
	Enabled bool            `json:"enabled"`
	Items   []images.Status `json:"items"`
}

func (s *Server) listImageUpdates(w http.ResponseWriter, r *http.Request) {
	if s.Images == nil {
		writeJSON(w, http.StatusOK, imageUpdatesResponse{Items: []images.Status{}})
		return
	}
	items, err := s.Images.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	running, last := s.Images.Running()
	out := imageUpdatesResponse{Running: running, Enabled: s.Images.Settings(r.Context()).Enabled, Items: items}
	if !last.IsZero() {
		out.LastRun = last.UnixMilli()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) checkImageUpdates(w http.ResponseWriter, r *http.Request) {
	if s.Images == nil {
		writeError(w, http.StatusServiceUnavailable, "image update checks are not available")
		return
	}
	started := s.Images.CheckNow()
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": started})
}

func (s *Server) getImageUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if s.Images == nil {
		writeJSON(w, http.StatusOK, images.DefaultSettings)
		return
	}
	writeJSON(w, http.StatusOK, s.Images.Settings(r.Context()))
}

func (s *Server) putImageUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var in images.Settings
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.Images == nil {
		writeError(w, http.StatusServiceUnavailable, "image update checks are not available")
		return
	}
	out, err := s.Images.SaveSettings(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "updates.settings", "image updates", "", true)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listRegistries(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Registries(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// registryInput is a registry to save. An empty password on update keeps
// the saved one.
type registryInput struct {
	Host     string `json:"host"`
	Username string `json:"username"`
	Password string `json:"password"`
	Insecure bool   `json:"insecure"`
}

var registryHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)

// normaliseRegistryHost accepts what people paste: https://ghcr.io/,
// index.docker.io, registry.lan:5000.
func normaliseRegistryHost(h string) (string, error) {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
	h = strings.TrimSuffix(h, "/")
	if i := strings.Index(h, "/"); i >= 0 {
		h = h[:i]
	}
	switch h {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com", "hub.docker.com":
		h = "docker.io"
	}
	if !registryHost.MatchString(h) {
		return "", errors.New("enter a registry host like ghcr.io, docker.io or registry.lan:5000")
	}
	return h, nil
}

func (s *Server) saveRegistry(w http.ResponseWriter, r *http.Request) {
	var in registryInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	host, err := normaliseRegistryHost(in.Host)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	reg := store.Registry{Host: host, Username: strings.TrimSpace(in.Username), Insecure: in.Insecure}
	if id, ok := idParam(r, "id"); ok {
		reg.ID = id
	}
	// No credentials is fine for a plain-HTTP registry on your network; a
	// password without a user name is a mistake.
	if in.Password != "" && reg.Username == "" {
		writeError(w, http.StatusBadRequest, "enter the user name for this password or token")
		return
	}
	if reg.ID == 0 && reg.Username == "" && !reg.Insecure {
		writeError(w, http.StatusBadRequest, "enter a user name and a password or token, or mark the registry as plain HTTP")
		return
	}
	if in.Password != "" {
		if s.Images == nil {
			writeError(w, http.StatusServiceUnavailable, "image update checks are not available")
			return
		}
		if reg.Secret, err = s.Images.SealSecret(in.Password); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	saved, err := s.Store.SaveRegistry(r.Context(), reg)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "registry not found")
		return
	case err != nil && strings.Contains(err.Error(), "UNIQUE"):
		writeError(w, http.StatusConflict, "credentials for "+host+" are already saved")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "registry.save", host, saved.Username, true)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) deleteRegistry(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.Store.DeleteRegistry(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "registry not found")
		return
	}
	s.audit(r, "registry.delete", "", "", true)
	w.WriteHeader(http.StatusNoContent)
}
