package api

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/gateway"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// EnrollmentTTL is how long an enrollment token stays valid.
const EnrollmentTTL = time.Hour

// Image and download locations used in install snippets.
const (
	AgentImage   = "ghcr.io/aljaz-h/mindon-agent:latest"
	ReleasesBase = "https://github.com/aljaz-h/mindon/releases/latest/download"
)

type enrollmentResponse struct {
	SystemID      string            `json:"systemId"`
	Token         string            `json:"token"`
	TokenRedacted string            `json:"tokenRedacted"`
	ExpiresAt     int64             `json:"expiresAt"`
	HubURL        string            `json:"hubUrl"`
	Insecure      bool              `json:"insecure"`
	Snippets      map[string]string `json:"snippets"`
}

func newSystemID() string {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "sys_" + string(b)
}

// createEnrollment creates a pending system and a single-use token, and
// returns ready-to-paste install snippets. The token is only ever shown here.
func (s *Server) createEnrollment(w http.ResponseWriter, r *http.Request) {
	var in systemInput
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if msg := in.clean(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	u, _ := currentUser(r)
	token := auth.NewToken(gateway.EnrollPrefix)
	exp := time.Now().Add(EnrollmentTTL)
	sys := store.System{ID: newSystemID(), Name: in.Name, Tags: in.Tags, Status: "pending"}
	if err := s.Store.CreateEnrollment(r.Context(), sys, auth.HashToken(token), u.ID, exp.UnixMilli()); err != nil {
		writeError(w, http.StatusInternalServerError, "could not create enrollment")
		return
	}
	hub := s.hubURL(r)
	insecure := strings.HasPrefix(hub, "http://")
	resp := enrollmentResponse{
		SystemID: sys.ID, Token: token, TokenRedacted: auth.Redact(token), ExpiresAt: exp.UnixMilli(),
		HubURL: hub, Insecure: insecure, Snippets: Snippets(hub, token, insecure),
	}
	if created, err := s.Store.System(r.Context(), sys.ID); err == nil {
		s.Live.Publish("", "system.update", created)
	}
	writeJSON(w, http.StatusCreated, resp)
}

// Snippets returns the three ways of installing an agent.
func Snippets(hub, token string, insecure bool) map[string]string {
	compose := fmt.Sprintf(`services:
  mindon-agent:
    image: %s
    container_name: mindon-agent
    restart: unless-stopped
    network_mode: host
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - /proc:/host/proc:ro
      - /sys:/host/sys:ro
      - mindon-agent:/var/lib/mindon-agent
    environment:
      HUB_URL: %s
      TOKEN: %s
`, AgentImage, hub, token)
	if insecure {
		compose += "      # The hub has no HTTPS yet. Remove this once it does.\n      INSECURE: \"true\"\n"
	}
	compose += "volumes:\n  mindon-agent:\n"

	insecureFlag, insecureEnv := "", ""
	if insecure {
		insecureFlag = " --insecure"
		insecureEnv = "Environment=INSECURE=true\n"
	}
	oneLiner := fmt.Sprintf("curl -fsSL %s/install.sh | sudo sh -s -- --hub %s --token %s%s", hub, hub, token, insecureFlag)

	systemd := fmt.Sprintf(`# 1. Download the agent (pick amd64, arm64 or armv7)
ARCH=amd64
sudo curl -fsSL -o /usr/local/bin/mindon-agent %s/mindon-agent_linux_$ARCH
sudo chmod 755 /usr/local/bin/mindon-agent

# 2. Create and start the service
sudo tee /etc/systemd/system/mindon-agent.service >/dev/null <<'EOF'
[Unit]
Description=Mindon agent
After=network-online.target
Wants=network-online.target

[Service]
Environment=HUB_URL=%s
Environment=TOKEN=%s
%sExecStart=/usr/local/bin/mindon-agent
StateDirectory=mindon-agent
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
sudo systemctl daemon-reload
sudo systemctl enable --now mindon-agent`, ReleasesBase, hub, token, insecureEnv)

	return map[string]string{"compose": compose, "oneliner": oneLiner, "systemd": systemd}
}

func (s *Server) demoConnect(w http.ResponseWriter, r *http.Request) {
	if s.Demo == nil {
		writeError(w, http.StatusNotFound, "only available in demo mode")
		return
	}
	if err := s.Demo.SimulateConnect(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) installScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(s.InstallSh)
}
