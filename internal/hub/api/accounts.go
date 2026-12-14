package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// ticketStore remembers sign-ins whose password was right but whose second
// factor is still to come. Tickets live five minutes and allow five tries.
type ticketStore struct {
	mu sync.Mutex
	m  map[string]*ticket
}

type ticket struct {
	userID  int64
	expires time.Time
	tries   int
}

const (
	ticketTTL   = 5 * time.Minute
	ticketTries = 5
)

func (t *ticketStore) issue(userID int64) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]*ticket{}
	}
	for k, v := range t.m {
		if time.Now().After(v.expires) {
			delete(t.m, k)
		}
	}
	id := auth.NewToken("")
	t.m[id] = &ticket{userID: userID, expires: time.Now().Add(ticketTTL)}
	return id
}

// try counts an attempt and returns the ticket's user; ok is false for
// unknown, expired or exhausted tickets.
func (t *ticketStore) try(id string) (int64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk, ok := t.m[id]
	if !ok || time.Now().After(tk.expires) || tk.tries >= ticketTries {
		delete(t.m, id)
		return 0, false
	}
	tk.tries++
	return tk.userID, true
}

func (t *ticketStore) done(id string) {
	t.mu.Lock()
	delete(t.m, id)
	t.mu.Unlock()
}

// loginTOTP finishes a sign-in with an authenticator code or a recovery code.
func (s *Server) loginTOTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.loginLimit.Allow(clientIP(r)) {
		s.signInFailed(r, "", "rate limited")
		w.Header().Set("Retry-After", "300")
		writeError(w, http.StatusTooManyRequests, "too many sign-in attempts: wait a few minutes")
		return
	}
	uid, ok := s.tickets.try(in.Ticket)
	if !ok {
		writeError(w, http.StatusUnauthorized, "this sign-in expired: enter your password again")
		return
	}
	u, err := s.Store.UserByID(r.Context(), uid)
	if err != nil || !u.TOTPEnabled {
		writeError(w, http.StatusUnauthorized, "this sign-in expired: enter your password again")
		return
	}
	// Each ticket allows 5 tries, but someone with the password can fetch
	// new tickets: cap the codes tried per account as well.
	codeKey := fmt.Sprintf("totp:%d", u.ID)
	if !s.accountLimit.Allow(codeKey) {
		w.Header().Set("Retry-After", "900")
		writeError(w, http.StatusTooManyRequests, "too many wrong codes: wait 15 minutes")
		return
	}
	if !s.checkSecondFactor(r, u, in.Code) {
		s.signInFailed(r, u.Username, "wrong two-factor code")
		writeError(w, http.StatusUnauthorized, "wrong code")
		return
	}
	s.tickets.done(in.Ticket)
	s.loginLimit.Reset(clientIP(r))
	s.accountLimit.Reset(codeKey)
	s.finishLogin(w, r, u)
}

// checkSecondFactor accepts a fresh authenticator code or an unused
// recovery code.
func (s *Server) checkSecondFactor(r *http.Request, u store.User, code string) bool {
	if secret, err := s.openTOTP(u); err == nil {
		if step, ok := auth.CheckTOTP(secret, code, time.Now()); ok {
			fresh, err := s.Store.UseTOTPStep(r.Context(), u.ID, step)
			return err == nil && fresh
		}
	}
	norm := auth.NormalizeRecoveryCode(code)
	if len(norm) != 12 {
		return false
	}
	used, err := s.Store.UseRecoveryCode(r.Context(), u.ID, auth.HashToken(norm))
	if used {
		s.Log.Info("recovery code used", "user_id", u.ID)
	}
	return err == nil && used
}

func (s *Server) openTOTP(u store.User) (string, error) {
	if u.TOTPSecret == "" || s.Box == nil {
		return "", errors.New("no secret")
	}
	b, err := s.Box.Open(u.TOTPSecret)
	return string(b), err
}

func hashRecovery(codes []string) []string {
	out := make([]string, len(codes))
	for i, c := range codes {
		out[i] = auth.HashToken(auth.NormalizeRecoveryCode(c))
	}
	return out
}

// --- the signed-in user's own account ---

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	var in struct {
		Name     string  `json:"name"`
		Username *string `json:"username"`
		Email    *string `json:"email"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cur, err := s.Store.UserByID(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	username, email := cur.Username, cur.Email
	if in.Username != nil {
		username = *in.Username
	}
	// The single sign-on link is by email, so SSO accounts keep theirs.
	if in.Email != nil && !cur.SSO {
		email = *in.Email
	}
	if username, email, err = cleanIdentity(username, email); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.Store.UpdateProfile(r.Context(), u.ID, username, email, truncate(strings.TrimSpace(in.Name), 80))
	if s.userWriteError(w, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	sess, _ := currentSession(r)
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.loginLimit.Allow("pw:" + clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "too many attempts: wait a few minutes")
		return
	}
	// Single sign-on users have no password yet and may set one.
	if u.PasswordHash != "" {
		if ok, _ := auth.CheckPassword(u.PasswordHash, in.Current); !ok {
			writeError(w, http.StatusForbidden, "current password is wrong")
			return
		}
	}
	if len(in.New) < minPasswordLen {
		writeError(w, http.StatusBadRequest, "use a password of at least 8 characters")
		return
	}
	hash, err := auth.HashPassword(in.New)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not hash password")
		return
	}
	if ok, _ := auth.CheckPassword(u.PasswordHash, in.New); ok && u.MustChangePassword {
		writeError(w, http.StatusBadRequest, "choose a password different from the one you were given")
		return
	}
	if err := s.Store.SetPassword(r.Context(), u.ID, hash, sess.TokenHash, false); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	s.audit(r, "account.password", u.Label(), "", true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) twoFactorStatus(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	left, _ := s.Store.RecoveryCodesLeft(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"enabled": u.TOTPEnabled, "recoveryLeft": left})
}

// twoFactorSetup creates a new secret (not active until confirmed).
func (s *Server) twoFactorSetup(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	if u.TOTPEnabled {
		writeError(w, http.StatusConflict, "two-factor sign-in is already on: turn it off first")
		return
	}
	secret := auth.NewTOTPSecret()
	sealed, err := s.Box.Seal([]byte(secret))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not store secret")
		return
	}
	if err := s.Store.SetTOTPSecret(r.Context(), u.ID, sealed); err != nil {
		writeError(w, http.StatusInternalServerError, "could not store secret")
		return
	}
	uri := auth.TOTPURI(secret, u.Label(), "Mindon")
	png, err := auth.QRCodePNG(uri)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not draw QR code")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "uri": uri, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
}

// twoFactorEnable confirms the secret with a first code and returns
// recovery codes, shown once.
func (s *Server) twoFactorEnable(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	secret, err := s.openTOTP(u)
	if err != nil || u.TOTPEnabled {
		writeError(w, http.StatusConflict, "start the setup again")
		return
	}
	step, ok := auth.CheckTOTP(secret, in.Code, time.Now())
	if !ok {
		writeError(w, http.StatusBadRequest, "that code is not right: check the time on your phone")
		return
	}
	codes := auth.NewRecoveryCodes(10)
	if err := s.Store.EnableTOTP(r.Context(), u.ID, step, hashRecovery(codes)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	s.audit(r, "account.2fa.enable", u.Label(), "", true)
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// requirePassword checks the current password again for sensitive changes.
// Single sign-on users without a password confirm with a code instead.
func (s *Server) confirmIdentity(r *http.Request, u store.User, password, code string) bool {
	if u.PasswordHash != "" {
		ok, _ := auth.CheckPassword(u.PasswordHash, password)
		return ok
	}
	return u.TOTPEnabled && s.checkSecondFactor(r, u, code)
}

func (s *Server) twoFactorDisable(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code,omitempty"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.loginLimit.Allow("pw:" + clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "too many attempts: wait a few minutes")
		return
	}
	if !s.confirmIdentity(r, u, in.Password, in.Code) {
		writeError(w, http.StatusForbidden, "password is wrong")
		return
	}
	if err := s.Store.DisableTOTP(r.Context(), u.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	s.audit(r, "account.2fa.disable", u.Label(), "", true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) twoFactorRecovery(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code,omitempty"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !u.TOTPEnabled {
		writeError(w, http.StatusConflict, "turn on two-factor sign-in first")
		return
	}
	if !s.loginLimit.Allow("pw:" + clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "too many attempts: wait a few minutes")
		return
	}
	if !s.confirmIdentity(r, u, in.Password, in.Code) {
		writeError(w, http.StatusForbidden, "password is wrong")
		return
	}
	codes := auth.NewRecoveryCodes(10)
	if err := s.Store.ReplaceRecoveryCodes(r.Context(), u.ID, hashRecovery(codes)); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// --- API keys ---

func (s *Server) listAPIKeys(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	owner := u.ID
	if r.URL.Query().Get("all") == "1" && u.Role == "admin" {
		owner = 0
	}
	keys, err := s.Store.ListAPIKeys(r.Context(), owner)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, keys)
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	var in struct {
		Name          string `json:"name"`
		Role          string `json:"role"`
		ExpiresInDays int    `json:"expiresInDays"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = truncate(strings.TrimSpace(in.Name), 80)
	if in.Name == "" {
		writeError(w, http.StatusBadRequest, "give the key a name, e.g. the script that uses it")
		return
	}
	if in.Role == "" {
		in.Role = "viewer"
	}
	if !store.ValidRole(in.Role) {
		writeError(w, http.StatusBadRequest, "role must be admin, editor or viewer")
		return
	}
	if store.RoleRank(in.Role) > store.RoleRank(u.Role) {
		writeError(w, http.StatusForbidden, "a key cannot have more rights than you")
		return
	}
	if in.ExpiresInDays < 0 || in.ExpiresInDays > 3650 {
		writeError(w, http.StatusBadRequest, "expiry must be between 0 (never) and 3650 days")
		return
	}
	tok := auth.NewToken(apiKeyPrefix)
	k := store.APIKey{UserID: u.ID, UserEmail: u.Label(), Name: in.Name, Prefix: tok[:len(apiKeyPrefix)+6], TokenHash: auth.HashToken(tok), Role: in.Role}
	if in.ExpiresInDays > 0 {
		k.ExpiresAt = time.Now().Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour).UnixMilli()
	}
	k, err := s.Store.CreateAPIKey(r.Context(), k)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create key")
		return
	}
	s.audit(r, "apikey.create", k.Name, k.Role, true)
	writeJSON(w, http.StatusCreated, map[string]any{"key": k, "token": tok})
}

func (s *Server) deleteAPIKey(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	owner := u.ID
	if u.Role == "admin" {
		owner = 0
	}
	if err := s.Store.DeleteAPIKey(r.Context(), id, owner); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "key not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	s.audit(r, "apikey.revoke", fmt.Sprint(id), "", true)
	w.WriteHeader(http.StatusNoContent)
}

// --- user management (admins) ---

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Name     string `json:"name"`
		Role     string `json:"role"`
		Password string `json:"password"`
		// MustChange asks them to choose their own password at first sign-in.
		MustChange *bool `json:"mustChangePassword"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	username, email, err := cleanIdentity(in.Username, in.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !store.ValidRole(in.Role) {
		writeError(w, http.StatusBadRequest, "role must be admin, editor or viewer")
		return
	}
	hash := ""
	if in.Password != "" || s.oidc == nil {
		if len(in.Password) < minPasswordLen {
			writeError(w, http.StatusBadRequest, "use a password of at least 8 characters")
			return
		}
		var err error
		if hash, err = auth.HashPassword(in.Password); err != nil {
			writeError(w, http.StatusInternalServerError, "could not hash password")
			return
		}
	}
	mustChange := hash != "" && (in.MustChange == nil || *in.MustChange)
	u, err := s.Store.CreateUser(r.Context(), store.User{Username: username, Email: email, Name: truncate(strings.TrimSpace(in.Name), 80),
		Role: in.Role, PasswordHash: hash, MustChangePassword: mustChange})
	if s.userWriteError(w, err) {
		return
	}
	s.audit(r, "user.create", u.Label(), u.Role, true)
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var in struct {
		Name     string  `json:"name"`
		Role     string  `json:"role"`
		Username *string `json:"username"`
		Email    *string `json:"email"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target, err := s.Store.UserByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	username, email := target.Username, target.Email
	if in.Username != nil {
		username = *in.Username
	}
	if in.Email != nil && !target.SSO {
		email = *in.Email
	}
	if username, email, err = cleanIdentity(username, email); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.Store.UpdateUser(r.Context(), id, username, email, truncate(strings.TrimSpace(in.Name), 80), in.Role)
	if s.userWriteError(w, err) {
		return
	}
	s.audit(r, "user.update", username, target.Role+" → "+in.Role, true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if me, _ := currentUser(r); me.ID == id {
		writeError(w, http.StatusBadRequest, "you cannot remove your own account")
		return
	}
	target, err := s.Store.UserByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if s.userWriteError(w, s.Store.DeleteUser(r.Context(), id)) {
		return
	}
	s.audit(r, "user.delete", target.Label(), "", true)
	w.WriteHeader(http.StatusNoContent)
}

// resetUser sets a new password and/or turns off two-factor sign-in for
// someone locked out. It signs them out everywhere.
func (s *Server) resetUser(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var in struct {
		Password  string `json:"password,omitempty"`
		TwoFactor bool   `json:"disableTwoFactor,omitempty"`
		// MustChange (default true) asks them to pick their own at next sign-in.
		MustChange *bool `json:"mustChangePassword,omitempty"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	target, err := s.Store.UserByID(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if in.Password == "" && !in.TwoFactor {
		writeError(w, http.StatusBadRequest, "nothing to reset")
		return
	}
	if in.Password != "" {
		if len(in.Password) < minPasswordLen {
			writeError(w, http.StatusBadRequest, "use a password of at least 8 characters")
			return
		}
		hash, err := auth.HashPassword(in.Password)
		mustChange := in.MustChange == nil || *in.MustChange
		if err != nil || s.Store.SetPassword(r.Context(), id, hash, "", mustChange) != nil {
			writeError(w, http.StatusInternalServerError, "could not save")
			return
		}
	}
	if in.TwoFactor {
		if err := s.Store.DisableTOTP(r.Context(), id); err != nil {
			writeError(w, http.StatusInternalServerError, "could not save")
			return
		}
	}
	s.audit(r, "user.reset", target.Label(), fmt.Sprintf("password=%t two-factor-off=%t", in.Password != "", in.TwoFactor), true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) userWriteError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrUsernameTaken), errors.Is(err, store.ErrEmailTaken):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrLastAdmin):
		writeError(w, http.StatusConflict, "keep at least one admin: promote someone else first")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "user not found")
	case strings.Contains(err.Error(), "unknown role"):
		writeError(w, http.StatusBadRequest, "role must be admin, editor or viewer")
	default:
		writeError(w, http.StatusInternalServerError, "database error")
	}
	return true
}
