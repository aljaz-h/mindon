package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

const (
	sessionCookie = "mindon_session"
	sessionTTL    = 30 * 24 * time.Hour
)

type ctxKey int

const (
	userKey ctxKey = iota
	sessKey
)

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
	User store.User `json:"user"`
	CSRF string     `json:"csrf"`
	Demo bool       `json:"demo"`
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	sess, _ := currentSession(r)
	s.baseURL.Store(s.hubURL(r))
	writeJSON(w, http.StatusOK, meResponse{User: u, CSRF: sess.CSRF, Demo: s.Cfg.Demo})
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.CountUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"needsSetup": n == 0, "demo": s.Cfg.Demo})
}

type credentials struct {
	Email    string `json:"email"`
	Name     string `json:"name,omitempty"`
	Password string `json:"password"`
}

const minPasswordLen = 8

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Email = strings.TrimSpace(in.Email)
	if _, err := mail.ParseAddress(in.Email); err != nil {
		writeError(w, http.StatusBadRequest, "enter a valid email address")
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
	u, err := s.Store.CreateFirstAdmin(r.Context(), in.Email, strings.TrimSpace(in.Name), hash)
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
	if !s.loginLimit.Allow(key) {
		w.Header().Set("Retry-After", "300")
		writeError(w, http.StatusTooManyRequests, "too many sign-in attempts: wait a few minutes")
		return
	}
	u, err := s.Store.UserByEmail(r.Context(), strings.TrimSpace(in.Email))
	if err != nil {
		auth.CheckDummy(in.Password)
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	}
	if ok, _ := auth.CheckPassword(u.PasswordHash, in.Password); !ok {
		writeError(w, http.StatusUnauthorized, "wrong email or password")
		return
	}
	s.loginLimit.Reset(key)
	csrf, err := s.startSession(w, r, u)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	writeJSON(w, http.StatusOK, meResponse{User: u, CSRF: csrf, Demo: s.Cfg.Demo})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if sess, ok := currentSession(r); ok {
		_ = s.Store.DeleteSession(r.Context(), sess.TokenHash)
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}
