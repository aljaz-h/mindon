// Package api serves the REST API, the browser WebSocket, the agent gateway
// and the embedded web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/config"
	"github.com/aljaz-h/mindon/internal/hub/gateway"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/hub/logs"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Demo is implemented by the demo seeder; nil outside demo mode.
type Demo interface {
	SimulateConnect(ctx context.Context, systemID string) error
}

// Server holds the API's dependencies.
type Server struct {
	Cfg        config.Config
	Store      *store.Store
	Ingest     *ingest.Service
	Live       *live.Broker
	Gateway    *gateway.Gateway
	Relay      *relay.Relay
	Logs       *logs.Service
	Log        *slog.Logger
	Web        fs.FS // built web app; may be empty
	InstallSh  []byte
	Demo       Demo
	loginLimit *auth.Limiter
}

// Handler builds the HTTP handler.
func (s *Server) Handler() http.Handler {
	s.loginLimit = auth.NewLimiter(10, 5*time.Minute)
	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

	r.Get("/agent/connect", s.Gateway.ServeHTTP)
	r.Get("/install.sh", s.installScript)

	r.Route("/api", func(r chi.Router) {
		r.Use(s.loadSession)
		r.Use(requireJSONBody)
		r.Get("/health", s.health)
		r.Get("/setup", s.setupStatus)
		r.Post("/setup", s.setup)
		r.Post("/auth/login", s.login)

		r.Group(func(r chi.Router) {
			r.Use(requireAuth)
			r.Use(requireCSRF)
			r.Get("/auth/me", s.me)
			r.Post("/auth/logout", s.logout)
			r.Get("/ws", s.browserWS)
			r.Get("/overview", s.overview)
			r.Get("/systems", s.listSystems)
			r.Get("/systems/{id}", s.getSystem)
			r.Get("/systems/{id}/metrics", s.systemMetrics)
			r.Get("/containers", s.listContainers)
			r.Get("/containers/{id}/metrics", s.containerMetrics)
			r.Get("/containers/{id}", s.getContainer)
			r.Get("/logs/search", s.searchLogs)
			r.Get("/logs/around", s.logsAround)
			r.Get("/logs/export", s.exportLogs)
			r.Get("/logs/settings", s.getLogSettings)
			r.Get("/log-alerts", s.listLogAlerts)
			r.With(requireRole("admin", "editor")).Patch("/systems/{id}", s.updateSystem)
			r.With(requireRole("admin")).Delete("/systems/{id}", s.deleteSystem)
			r.With(requireRole("admin")).Put("/systems/{id}/settings", s.updateSystemSettings)
			r.With(requireRole("admin", "editor")).Patch("/containers/{id}", s.patchContainer)
			r.With(requireRole("admin")).Post("/containers/{id}/actions", s.containerAction)
			r.With(requireRole("admin")).Get("/containers/{id}/shell", s.containerShell)
			r.With(requireRole("admin")).Put("/logs/settings", s.putLogSettings)
			r.With(requireRole("admin", "editor")).Post("/log-alerts", s.saveLogAlert)
			r.With(requireRole("admin", "editor")).Put("/log-alerts/{id}", s.saveLogAlert)
			r.With(requireRole("admin", "editor")).Delete("/log-alerts/{id}", s.deleteLogAlert)
			r.With(requireRole("admin")).Get("/audit", s.listAudit)
			r.With(requireRole("admin")).Post("/enrollments", s.createEnrollment)
			r.With(requireRole("admin")).Post("/demo/connect/{id}", s.demoConnect)
		})
		r.NotFound(func(w http.ResponseWriter, r *http.Request) { writeError(w, http.StatusNotFound, "not found") })
	})

	r.Handle("/*", s.static())
	return r
}

// securityHeaders sets a strict CSP and friends. Styles allow 'unsafe-inline'
// because dialog and chart libraries set inline styles.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

// requireJSONBody makes state-changing calls send JSON. Browsers cannot send
// a JSON content type cross-site without a CORS preflight, which we never
// allow, so this is a CSRF guard for the endpoints that run before a session
// exists (setup, login).
func requireJSONBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodDelete {
			ct := r.Header.Get("Content-Type")
			if !strings.HasPrefix(ct, "application/json") {
				writeError(w, http.StatusUnsupportedMediaType, "send application/json")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("invalid JSON body")
	}
	return nil
}

// clientIP is the address used for rate limiting. chi's RealIP already
// applied X-Forwarded-For / X-Real-IP.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// requestIsTLS reports whether the browser used HTTPS, directly or through a
// reverse proxy.
func requestIsTLS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// hubURL is the base URL agents should use.
func (s *Server) hubURL(r *http.Request) string {
	if s.Cfg.PublicURL != "" {
		return s.Cfg.PublicURL
	}
	scheme := "http"
	if requestIsTLS(r) {
		scheme = "https"
	}
	host := r.Host
	if fh := r.Header.Get("X-Forwarded-Host"); fh != "" {
		host = strings.TrimSpace(strings.Split(fh, ",")[0])
	}
	return scheme + "://" + host
}
