package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/version"
)

const (
	sessionCookie = "mindon_session"
	sessionTTL    = 30 * 24 * time.Hour
)

type ctxKey int

const (
	userKey ctxKey = iota
	sessKey
	apiKeyKey
)

// apiKeyPrefix starts every API key, so leaked keys are easy to spot.
const apiKeyPrefix = "mdk_"

func currentAPIKey(r *http.Request) (store.APIKey, bool) {
	k, ok := r.Context().Value(apiKeyKey).(store.APIKey)
	return k, ok
}

func currentUser(r *http.Request) (store.User, bool) {
	u, ok := r.Context().Value(userKey).(store.User)
	return u, ok
}

func currentSession(r *http.Request) (store.Session, bool) {
	s, ok := r.Context().Value(sessKey).(store.Session)
	return s, ok
}

// loadSession attaches the signed-in user, if any, to the request.
func (s *Server) loadSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && strings.HasPrefix(tok, apiKeyPrefix) {
			s.loadAPIKey(w, r, strings.TrimSpace(tok), next)
			return
		}
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		hash := auth.HashToken(c.Value)
		sess, err := s.Store.SessionByHash(r.Context(), hash)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		u, err := s.Store.UserByID(r.Context(), sess.UserID)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		// Sliding expiry, written at most once a day.
		if time.Until(time.UnixMilli(sess.ExpiresAt)) < sessionTTL-24*time.Hour {
			exp := time.Now().Add(sessionTTL)
			_ = s.Store.TouchSession(r.Context(), hash, exp.UnixMilli())
			setSessionCookie(w, r, c.Value, exp)
		}
		ctx := context.WithValue(r.Context(), userKey, u)
		ctx = context.WithValue(ctx, sessKey, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// loadAPIKey authenticates a script by its API key. The request acts as the
// key's owner with the lower of the key's and the owner's role. A bad key is
// refused outright rather than treated as signed out.
func (s *Server) loadAPIKey(w http.ResponseWriter, r *http.Request, tok string, next http.Handler) {
	k, err := s.Store.APIKeyByHash(r.Context(), auth.HashToken(tok))
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid or expired API key")
		return
	}
	u, err := s.Store.UserByID(r.Context(), k.UserID)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid or expired API key")
		return
	}
	_ = s.Store.TouchAPIKey(r.Context(), k.ID)
	u.Role = store.LowerRole(u.Role, k.Role)
	ctx := context.WithValue(r.Context(), userKey, u)
	ctx = context.WithValue(ctx, apiKeyKey, k)
	next.ServeHTTP(w, r.WithContext(ctx))
}

// requireSession refuses API keys: account security (passwords, two-factor,
// minting keys) needs a person in a browser.
func requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := currentAPIKey(r); ok {
			writeError(w, http.StatusForbidden, "API keys cannot do this: sign in instead")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requirePasswordChosen holds back an account whose password an admin chose:
// until its owner picks a new one, it may only read who it is, change the
// password or sign out.
func requirePasswordChosen(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := currentUser(r)
		// API keys are their own credential: a reset doesn't stop scripts.
		if _, isKey := r.Context().Value(apiKeyKey).(store.APIKey); u.MustChangePassword && !isKey {
			switch r.URL.Path {
			case "/api/auth/me", "/api/auth/logout", "/api/account/password":
			default:
				writeError(w, http.StatusForbidden, "choose a new password first")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := currentUser(r); !ok {
			writeError(w, http.StatusUnauthorized, "sign in required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireCSRF checks the X-CSRF-Token header on state-changing requests
// against the token bound to the session.
func requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		// API keys travel in a header a browser never adds by itself.
		if _, ok := currentAPIKey(r); ok {
			next.ServeHTTP(w, r)
			return
		}
		sess, _ := currentSession(r)
		got := r.Header.Get("X-CSRF-Token")
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) != 1 {
			writeError(w, http.StatusForbidden, "missing or invalid CSRF token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func requireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, _ := currentUser(r)
			for _, role := range roles {
				if u.Role == role {
					next.ServeHTTP(w, r)
					return
				}
			}
			writeError(w, http.StatusForbidden, "your role cannot do this")
		})
	}
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: exp, MaxAge: int(time.Until(exp).Seconds()),
		HttpOnly: true, Secure: requestIsTLS(r), SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: requestIsTLS(r), SameSite: http.SameSiteLaxMode})
}

// startSession creates a fresh session (rotating any previous one) and sets
// the cookie.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User) (string, error) {
	if old, ok := currentSession(r); ok {
		_ = s.Store.DeleteSession(r.Context(), old.TokenHash)
	}
	token := auth.NewToken("")
	csrf := auth.NewToken("")
	exp := time.Now().Add(sessionTTL)
	ua := r.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	if err := s.Store.CreateSession(r.Context(), store.Session{TokenHash: auth.HashToken(token), UserID: u.ID, CSRF: csrf, ExpiresAt: exp.UnixMilli()}, clientIP(r), ua); err != nil {
		return "", err
	}
	setSessionCookie(w, r, token, exp)
	return csrf, nil
}

type meResponse struct {
	User    store.User `json:"user"`
	CSRF    string     `json:"csrf"`
	Demo    bool       `json:"demo"`
	Version string     `json:"version,omitempty"`
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	sess, _ := currentSession(r)
	s.baseURL.Store(s.hubURL(r))
	writeJSON(w, http.StatusOK, meResponse{User: u, CSRF: sess.CSRF, Demo: s.Cfg.Demo, Version: version.Version})
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.CountUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	out := map[string]any{"needsSetup": n == 0, "demo": s.Cfg.Demo, "setupCodeRequired": n == 0 && s.SetupCode != ""}
	if s.oidc != nil {
		out["sso"] = map[string]any{"name": s.Cfg.OIDC.Name, "passwordHidden": s.Cfg.OIDC.DisablePassword}
	}
	writeJSON(w, http.StatusOK, out)
}

type credentials struct {
	// Login is a username or an email; Email is accepted for older clients.
	Login     string `json:"login,omitempty"`
	Username  string `json:"username,omitempty"`
	Email     string `json:"email"`
	Name      string `json:"name,omitempty"`
	Password  string `json:"password"`
	SetupCode string `json:"setupCode,omitempty"`
}

const minPasswordLen = 8

var usernameRe = regexp.MustCompile(`^[\p{L}\p{N}._@+-]{2,64}$`)

// cleanIdentity checks a username and an optional email. With no username,
// the email is used as one.
func cleanIdentity(username, email string) (string, string, error) {
	username, email = strings.TrimSpace(username), strings.TrimSpace(email)
	if email != "" {
		if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
			return "", "", errors.New("enter a valid email address, or leave it empty")
		}
	}
	if username == "" {
		username = email
	}
	if !usernameRe.MatchString(username) {
		return "", "", errors.New("choose a username of 2–64 letters, digits or . _ - @ + (no spaces)")
	}
	return username, email, nil
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.SetupCode != "" {
		if !s.loginLimit.Allow(clientIP(r)) {
			w.Header().Set("Retry-After", "300")
			writeError(w, http.StatusTooManyRequests, "too many attempts: wait a few minutes")
			return
		}
		want, got := auth.NormalizeRecoveryCode(s.SetupCode), auth.NormalizeRecoveryCode(in.SetupCode)
		if subtle.ConstantTimeCompare([]byte(want), []byte(got)) != 1 {
			writeError(w, http.StatusForbidden, "wrong setup code: it is printed in the hub's log (docker logs mindon)")
			return
		}
	}
	username, email, err := cleanIdentity(in.Username, in.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(in.Password) < minPasswordLen {
		writeError(w, http.StatusBadRequest, "use a password of at least 8 characters")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not hash password")
		return
	}
	u, err := s.Store.CreateFirstAdmin(r.Context(), username, email, truncate(strings.TrimSpace(in.Name), 80), hash)
	if errors.Is(err, store.ErrSetupDone) {
		writeError(w, http.StatusConflict, "an admin account already exists: sign in instead")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create account")
		return
	}
	csrf, err := s.startSession(w, r, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	s.Log.Info("admin account created", "user_id", u.ID)
	writeJSON(w, http.StatusCreated, meResponse{User: u, CSRF: csrf, Demo: s.Cfg.Demo})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	key := clientIP(r)
	login := strings.TrimSpace(in.Login)
	if login == "" {
		login = strings.TrimSpace(in.Email)
	}
	acct := "acct:" + strings.ToLower(login)
	if !s.loginLimit.Allow(key) || !s.accountLimit.Allow(acct) {
		s.signInFailed(r, login, "rate limited")
		w.Header().Set("Retry-After", "300")
		writeError(w, http.StatusTooManyRequests, "too many sign-in attempts: wait a few minutes")
		return
	}
	u, err := s.Store.UserByLogin(r.Context(), login)
	if err != nil || login == "" {
		auth.CheckDummy(in.Password)
		s.signInFailed(r, login, "wrong username or password")
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	if ok, _ := auth.CheckPassword(u.PasswordHash, in.Password); !ok {
		s.signInFailed(r, login, "wrong username or password")
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	if u.TOTPEnabled {
		writeJSON(w, http.StatusOK, map[string]any{"totpRequired": true, "ticket": s.tickets.issue(u.ID)})
		return
	}
	s.loginLimit.Reset(key)
	s.accountLimit.Reset(acct)
	s.finishLogin(w, r, u)
}

// signInFailed logs a refused sign-in with the visitor's address, one line
// in a fixed shape, so CrowdSec or fail2ban reading the hub's log can ban
// whoever keeps guessing. The same reason is logged whether or not the
// account exists.
func (s *Server) signInFailed(r *http.Request, login, reason string) {
	if len(login) > 64 {
		login = login[:64]
	}
	s.Log.Warn("sign-in failed", "ip", clientIP(r), "login", login, "reason", reason)
}

// finishLogin starts the session once every factor has been checked.
func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, u store.User) {
	csrf, err := s.startSession(w, r, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	_ = s.Store.MarkLogin(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, meResponse{User: u, CSRF: csrf, Demo: s.Cfg.Demo, Version: version.Version})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if sess, ok := currentSession(r); ok {
		_ = s.Store.DeleteSession(r.Context(), sess.TokenHash)
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}
