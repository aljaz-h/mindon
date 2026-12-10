package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/update"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// updates tells the app whether a newer hub release exists.
func (s *Server) updates(w http.ResponseWriter, r *http.Request) {
	if s.Updates == nil {
		writeJSON(w, http.StatusOK, update.Info{})
		return
	}
	writeJSON(w, http.StatusOK, s.Updates.Info())
}

// releaseArch maps Go's GOARCH (as agents report it) to release asset names.
func releaseArch(goarch string) string {
	if goarch == "arm" {
		return "armv7"
	}
	return goarch
}

// updateAgent asks a remote agent to install the latest release.
func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sys, err := s.Store.System(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "server not found")
		return
	}
	if !slices.Contains(sys.AgentFeatures, protocol.FeatureUpdate) {
		writeError(w, http.StatusConflict, "this agent cannot update itself: in Docker, pull the new image; otherwise run the install command again")
		return
	}
	if s.Updates == nil {
		writeError(w, http.StatusServiceUnavailable, update.ErrNoRelease.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	bin, err := s.Updates.Agent(ctx, releaseArch(sys.Arch))
	cancel()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if !update.Newer(bin.Version, sys.AgentVersion) {
		writeError(w, http.StatusConflict, "the agent already runs "+sys.AgentVersion)
		return
	}
	res, err := s.Relay.Update(r.Context(), id, protocol.AgentUpdate{Version: bin.Version, URL: bin.URL, SHA256: bin.SHA256}, 6*time.Minute)
	if errors.Is(err, relay.ErrOffline) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.audit(r, "agent.update", sys.Name, err.Error(), false)
		writeError(w, http.StatusGatewayTimeout, err.Error())
		return
	}
	s.audit(r, "agent.update", sys.Name, bin.Version+" "+res.Error, res.OK)
	writeJSON(w, http.StatusOK, res)
}
