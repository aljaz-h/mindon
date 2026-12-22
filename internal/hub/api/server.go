// Package api serves the REST API, the browser WebSocket, the agent gateway
// and the embedded web app.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/aljaz-h/mindon/internal/hub/images"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/backup"
	"github.com/aljaz-h/mindon/internal/hub/config"
	"github.com/aljaz-h/mindon/internal/hub/gateway"
	"github.com/aljaz-h/mindon/internal/hub/incidents"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/hub/logs"
	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/hub/update"
)

// Demo is implemented by the demo seeder; nil outside demo mode.
type Demo interface {
	SimulateConnect(ctx context.Context, systemID string) error
}

// Server holds the API's dependencies.
type Server struct {
	Cfg       config.Config
	Store     *store.Store
	Ingest    *ingest.Service
	Live      *live.Broker
	Gateway   *gateway.Gateway
	Relay     *relay.Relay
	Logs      *logs.Service
	Monitors  *monitor.Engine
	Checker   *monitor.Checker
	Notifier  *notify.Notifier
	Incidents *incidents.Manager
	Log       *slog.Logger
	Web       fs.FS // built web app; may be empty
	InstallSh []byte
	Demo      Demo
	Box       *secretbox.Box
	Backups   *backup.Service
	Updates   *update.Checker
	Images    *images.Service
	// Restart stops the hub and starts it again in place; nil when the
	// process cannot re-execute itself.
	Restart func()
	// SetupCode must accompany the first admin's creation, so a stranger who
	// finds a fresh hub first cannot claim it. Empty means not required
	// (demo mode, tests, or an admin already exists).
	SetupCode  string
	loginLimit *auth.Limiter
	// accountLimit slows guessing one account from many addresses.
	accountLimit *auth.Limiter
	tickets      ticketStore
	oidc         *oidcClient
	baseURL      atomic.Value // string: last URL a signed-in browser used
}

// BaseURL is the hub's address for links in notifications: MINDON_PUBLIC_URL,
// or the address the last signed-in browser used.
func (s *Server) BaseURL() string {
	if s.Cfg.PublicURL != "" {
		return s.Cfg.PublicURL
	}
	v, _ := s.baseURL.Load().(string)
	return v
}

// Handler builds the HTTP handler.
func (s *Server) Handler() http.Handler {
	s.loginLimit = auth.NewLimiter(10, 5*time.Minute)
	s.accountLimit = auth.NewLimiter(30, 15*time.Minute)
	s.oidc = newOIDC(s.Cfg.OIDC)
	r := chi.NewRouter()
	trust, err := parseProxyTrust(s.Cfg.TrustedProxies)
	if err != nil {
		s.Log.Warn("ignoring forwarded headers", "err", err)
		trust = proxyTrust{none: true}
	}
	r.Use(realIP(trust))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

	r.Get("/agent/connect", s.Gateway.ServeHTTP)
	// Heartbeats from cron jobs and scripts: no session, the token is the key.
	r.Get("/push/{token}", s.push)
	r.Post("/push/{token}", s.push)
	r.Get("/install.sh", s.installScript)
	r.With(s.loadSession).Get("/metrics", s.metrics)

	r.Route("/api", func(r chi.Router) {
		r.Use(s.loadSession)
		r.Use(requireJSONBody)
		r.Get("/health", s.health)
		r.Get("/openapi.json", s.openapi)
		r.Get("/setup", s.setupStatus)
		r.Post("/setup", s.setup)
		r.Post("/auth/login", s.login)
		r.Post("/auth/login/totp", s.loginTOTP)
		r.Get("/auth/sso/start", s.ssoStart)
		r.Get("/auth/sso/callback", s.ssoCallback)
		r.Get("/public/status", s.publicStatusByDomain)
		r.Get("/public/status/{slug}", s.publicStatusBySlug)
		r.Get("/public/badge/{slug}", s.statusBadge)
		r.Get("/public/badge/{slug}/{monitor}", s.statusBadge)
		r.Get("/public/start", s.publicStartPage)
		r.Get("/public/start-icons/{id}", s.startIcon)

		r.Group(func(r chi.Router) {
			r.Use(requireAuth)
			r.Use(requireCSRF)
			r.Use(requirePasswordChosen)
			r.Get("/auth/me", s.me)
			r.Post("/auth/logout", s.logout)
			r.Group(func(r chi.Router) {
				r.Use(requireSession)
				r.Put("/account", s.updateAccount)
				r.Put("/account/password", s.changePassword)
				r.Get("/account/2fa", s.twoFactorStatus)
				r.Post("/account/2fa/setup", s.twoFactorSetup)
				r.Post("/account/2fa/enable", s.twoFactorEnable)
				r.Post("/account/2fa/disable", s.twoFactorDisable)
				r.Post("/account/2fa/recovery", s.twoFactorRecovery)
				r.Get("/api-keys", s.listAPIKeys)
				r.Post("/api-keys", s.createAPIKey)
				r.Delete("/api-keys/{id}", s.deleteAPIKey)
			})
			r.Get("/ws", s.browserWS)
			r.Get("/overview", s.overview)
			r.Get("/systems", s.listSystems)
			r.Get("/systems/{id}", s.getSystem)
			r.Get("/systems/{id}/metrics", s.systemMetrics)
			r.Get("/systems/{id}/container-metrics", s.systemContainerMetrics)
			r.Get("/systems/{id}/detail", s.systemDetail)
			r.Get("/containers", s.listContainers)
			r.Get("/containers/{id}/metrics", s.containerMetrics)
			r.Get("/containers/{id}", s.getContainer)
			r.Get("/containers/{id}/instances", s.containerInstances)
			r.Get("/logs/search", s.searchLogs)
			r.Get("/logs/around", s.logsAround)
			r.Get("/logs/export", s.exportLogs)
			r.Get("/logs/settings", s.getLogSettings)
			r.Get("/log-alerts", s.listLogAlerts)
			r.Get("/monitors", s.listMonitors)
			r.Get("/monitors/suggestions", s.monitorSuggestions)
			r.Get("/monitors/{id}", s.getMonitor)
			r.Get("/monitors/{id}/series", s.monitorSeries)
			r.Get("/notifications", s.listNotifications)
			r.Get("/channels", s.listChannels)
			// Devices belong to a person in a browser, never to an API key.
			r.With(requireSession).Get("/push", s.getPush)
			r.With(requireSession).Post("/push/devices", s.addPushDevice)
			r.With(requireSession).Delete("/push/devices/{id}", s.deletePushDevice)
			r.Get("/maintenance", s.listMaintenance)
			r.Get("/status-pages", s.listStatusPages)
			r.Get("/status-pages/{id}", s.getStatusPage)
			r.Get("/incidents", s.listIncidents)
			r.Get("/incidents/{id}", s.getIncident)
			r.Get("/alert-rules", s.listAlertRules)
			r.Get("/silences", s.listSilences)
			r.Get("/updates", s.updates)
			r.Get("/image-updates", s.listImageUpdates)
			r.Get("/start", s.getStart)
			r.Group(func(r chi.Router) {
				r.Use(requireRole("admin", "editor"))
				r.Post("/monitors", s.saveMonitor)
				r.Post("/monitors/test", s.testMonitor)
				r.Put("/monitors/{id}", s.saveMonitor)
				r.Post("/monitors/{id}/test", s.testMonitor)
				r.Delete("/monitors/{id}", s.deleteMonitor)
				r.Post("/monitors/{id}/pause", s.pauseMonitor)
				r.Post("/maintenance", s.saveMaintenance)
				r.Put("/maintenance/{id}", s.saveMaintenance)
				r.Delete("/maintenance/{id}", s.deleteMaintenance)
				r.Post("/status-pages", s.saveStatusPage)
				r.Put("/status-pages/{id}", s.saveStatusPage)
				r.Delete("/status-pages/{id}", s.deleteStatusPage)
				r.Post("/status-pages/{id}/incidents", s.saveStatusIncident)
				r.Put("/status-pages/{id}/incidents/{iid}", s.saveStatusIncident)
				r.Delete("/status-pages/{id}/incidents/{iid}", s.deleteStatusIncident)
				r.Post("/incidents/{id}/post", s.postIncident)
				r.Post("/incidents/{id}/{action}", s.incidentAction)
				r.Post("/alert-rules", s.saveAlertRule)
				r.Put("/alert-rules/{id}", s.saveAlertRule)
				r.Delete("/alert-rules/{id}", s.deleteAlertRule)
				r.Post("/silences", s.addSilence)
				r.Delete("/silences/{id}", s.endSilence)
				r.Post("/image-updates/check", s.checkImageUpdates)
				r.Post("/start/groups", s.saveStartGroup)
				r.Put("/start/groups/{id}", s.saveStartGroup)
				r.Delete("/start/groups/{id}", s.deleteStartGroup)
				r.Post("/start/tiles", s.saveStartTile)
				r.Put("/start/tiles/{id}", s.saveStartTile)
				r.Delete("/start/tiles/{id}", s.deleteStartTile)
				r.Put("/start/layout", s.putStartLayout)
				r.Get("/start/suggestions", s.startSuggestions)
				r.Post("/start/icons", s.uploadStartIcon)
				r.Post("/start/icons/fetch", s.fetchStartIcon)
			})
			r.Group(func(r chi.Router) {
				r.Use(requireRole("admin"))
				r.Post("/channels", s.saveChannel)
				r.Post("/channels/test", s.testChannel)
				r.Put("/channels/{id}", s.saveChannel)
				r.Post("/channels/{id}/test", s.testChannel)
				r.Delete("/channels/{id}", s.deleteChannel)
				r.Put("/settings/quiet-hours", s.putQuietHours)
				r.Get("/users", s.listUsers)
				r.Post("/users", s.createUser)
				r.Put("/users/{id}", s.updateUser)
				r.Delete("/users/{id}", s.deleteUser)
				r.Post("/users/{id}/reset", s.resetUser)
				r.Get("/backups", s.getBackups)
				r.Get("/backups/download", s.downloadBackup)
				r.Put("/backups/settings", s.putBackupSettings)
				r.Post("/backups/run", s.runBackup)
				r.With(requireSession).Post("/backups/restore", s.restoreBackup)
				r.With(requireSession).Post("/hub/restart", s.restartHub)
				r.Put("/start/settings", s.putStartSettings)
				r.Get("/image-updates/settings", s.getImageUpdateSettings)
				r.Put("/image-updates/settings", s.putImageUpdateSettings)
				r.Get("/registries", s.listRegistries)
				r.Post("/registries", s.saveRegistry)
				r.Put("/registries/{id}", s.saveRegistry)
				r.Delete("/registries/{id}", s.deleteRegistry)
			})
			r.With(requireRole("admin", "editor")).Patch("/systems/{id}", s.updateSystem)
			r.With(requireRole("admin")).Delete("/systems/{id}", s.deleteSystem)
			r.With(requireRole("admin")).Put("/systems/{id}/settings", s.updateSystemSettings)
			r.With(requireRole("admin")).Get("/security", s.security)
			r.With(requireRole("admin")).Get("/containers/{id}/inspect", s.containerInspect)
			r.With(requireRole("admin")).Post("/systems/{id}/update", s.updateAgent)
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
		if requestIsTLS(r) {
			// Browsers that once reached the hub over HTTPS refuse plain HTTP
			// for a year. Sub-domains are left alone: they may be other apps.
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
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
			// Backup uploads are binary; the session's CSRF token guards them.
			if r.URL.Path == "/api/backups/restore" && (ct == "application/octet-stream" || ct == "application/gzip") {
				next.ServeHTTP(w, r)
				return
			}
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

// clientIP is the address used for rate limiting; realIP has already
// replaced a trusted proxy's address with the browser's.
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
