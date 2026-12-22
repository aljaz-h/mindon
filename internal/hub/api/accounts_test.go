package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/config"
)

// as returns a client signed in as another user of the same hub.
func (h *testHub) as(t *testing.T, email, password string) *testHub {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	o := &testHub{Server: h.Server, st: h.st, relay: h.relay, logs: h.logs, in: h.in, client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
	code, out := o.do(t, "POST", "/api/auth/login", map[string]string{"email": email, "password": password})
	if code != 200 {
		t.Fatalf("login %s: %d %v", email, code, out)
	}
	o.csrf, _ = out["csrf"].(string)
	return o
}

// bearer calls the API with an API key and no cookies or CSRF token.
func (h *testHub) bearer(t *testing.T, key, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, h.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestUsersAndRoles(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	code, out := h.do(t, "POST", "/api/users", map[string]any{"email": "viewer@example.com", "role": "viewer", "password": "viewer-pass", "mustChangePassword": false})
	if code != http.StatusCreated {
		t.Fatalf("create viewer: %d %v", code, out)
	}
	vid := int64(out["id"].(float64))
	if code, _ := h.do(t, "POST", "/api/users", map[string]string{"email": "VIEWER@example.com", "role": "viewer", "password": "viewer-pass"}); code != http.StatusConflict {
		t.Fatalf("duplicate email: %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/users", map[string]string{"email": "x@example.com", "role": "root", "password": "viewer-pass"}); code != http.StatusBadRequest {
		t.Fatalf("bad role: %d", code)
	}

	v := h.as(t, "viewer@example.com", "viewer-pass")
	if code, _ := v.do(t, "GET", "/api/monitors", nil); code != 200 {
		t.Fatalf("viewer read: %d", code)
	}
	if code, _ := v.do(t, "POST", "/api/monitors", map[string]any{"name": "x", "type": "http"}); code != http.StatusForbidden {
		t.Fatalf("viewer write: %d", code)
	}
	if code, _ := v.do(t, "GET", "/api/users", nil); code != http.StatusForbidden {
		t.Fatalf("viewer lists users: %d", code)
	}

	// Promote to editor: monitor writes now pass the role check.
	if code, _ := h.do(t, "PUT", fmt.Sprintf("/api/users/%d", vid), map[string]string{"name": "Eddie", "role": "editor"}); code != http.StatusNoContent {
		t.Fatalf("promote: %d", code)
	}
	if code, _ := v.do(t, "POST", "/api/monitors", map[string]any{"name": "x", "type": "nope"}); code == http.StatusForbidden {
		t.Fatalf("editor still forbidden")
	}

	// The last admin can neither be demoted nor deleted.
	if code, _ := h.do(t, "PUT", "/api/users/1", map[string]string{"role": "viewer"}); code != http.StatusConflict {
		t.Fatalf("demote last admin: %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/users/1", nil); code != http.StatusBadRequest {
		t.Fatalf("delete self: %d", code)
	}

	// Password reset signs the user out everywhere.
	if code, _ := h.do(t, "POST", fmt.Sprintf("/api/users/%d/reset", vid), map[string]any{"password": "brand-new-pass", "mustChangePassword": false}); code != http.StatusNoContent {
		t.Fatalf("reset: %d", code)
	}
	if code, _ := v.do(t, "GET", "/api/monitors", nil); code != http.StatusUnauthorized {
		t.Fatalf("session survived reset: %d", code)
	}
	v = h.as(t, "viewer@example.com", "brand-new-pass")

	// Own password change needs the current one and keeps this session.
	if code, _ := v.do(t, "PUT", "/api/account/password", map[string]string{"current": "wrong-wrong", "new": "another-pass"}); code != http.StatusForbidden {
		t.Fatalf("wrong current password: %d", code)
	}
	if code, _ := v.do(t, "PUT", "/api/account/password", map[string]string{"current": "brand-new-pass", "new": "another-pass"}); code != http.StatusNoContent {
		t.Fatalf("change password: %d", code)
	}
	if code, _ := v.do(t, "GET", "/api/auth/me", nil); code != 200 {
		t.Fatalf("own session dropped: %d", code)
	}

	if code, _ := h.do(t, "DELETE", fmt.Sprintf("/api/users/%d", vid), nil); code != http.StatusNoContent {
		t.Fatalf("delete user: %d", code)
	}
	if code, _ := v.do(t, "GET", "/api/auth/me", nil); code != http.StatusUnauthorized {
		t.Fatalf("deleted user still signed in: %d", code)
	}
}

// An admin creates "anna" with no email and a password she must replace;
// she signs in with her username and can do nothing else until she does.
func TestUsernameAndFirstPassword(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	code, out := h.do(t, "POST", "/api/users", map[string]any{"username": "anna", "role": "editor", "password": "given-pass-1"})
	if code != http.StatusCreated || out["mustChangePassword"] != true || out["email"] != "" {
		t.Fatalf("create: %d %v", code, out)
	}
	id := int64(out["id"].(float64))
	if code, _ := h.do(t, "POST", "/api/users", map[string]any{"username": "ANNA", "role": "viewer", "password": "given-pass-1"}); code != http.StatusConflict {
		t.Fatalf("duplicate username: %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/users", map[string]any{"username": "has space", "role": "viewer", "password": "given-pass-1"}); code != http.StatusBadRequest {
		t.Fatalf("bad username: %d", code)
	}
	// Two accounts without email may coexist.
	if code, out := h.do(t, "POST", "/api/users", map[string]any{"username": "ben", "role": "viewer", "password": "given-pass-2"}); code != http.StatusCreated {
		t.Fatalf("second user without email: %d %v", code, out)
	}

	a := &testHub{Server: h.Server, client: newClient()}
	code, out = a.do(t, "POST", "/api/auth/login", map[string]any{"login": "Anna", "password": "given-pass-1"})
	if code != 200 {
		t.Fatalf("login by username: %d %v", code, out)
	}
	a.csrf = out["csrf"].(string)
	if code, _ := a.do(t, "GET", "/api/monitors", nil); code != http.StatusForbidden {
		t.Fatalf("must-change account read monitors: %d", code)
	}
	if code, _ := a.do(t, "PUT", "/api/account/password", map[string]string{"current": "given-pass-1", "new": "given-pass-1"}); code != http.StatusBadRequest {
		t.Fatalf("kept the given password: %d", code)
	}
	if code, _ := a.do(t, "PUT", "/api/account/password", map[string]string{"current": "given-pass-1", "new": "annas-own-pass"}); code != http.StatusNoContent {
		t.Fatalf("choose password: %d", code)
	}
	if code, _ := a.do(t, "GET", "/api/monitors", nil); code != 200 {
		t.Fatalf("after choosing a password: %d", code)
	}

	// The admin sets a new password (she forgot hers): she must choose again.
	if code, _ := h.do(t, "POST", fmt.Sprintf("/api/users/%d/reset", id), map[string]any{"password": "temporary-9"}); code != http.StatusNoContent {
		t.Fatalf("admin sets password: %d", code)
	}
	a = &testHub{Server: h.Server, client: newClient()}
	if code, out := a.do(t, "POST", "/api/auth/login", map[string]any{"login": "anna", "password": "temporary-9"}); code != 200 || out["user"].(map[string]any)["mustChangePassword"] != true {
		t.Fatalf("login after reset: %d %v", code, out)
	}

	// Email is optional, but valid when given, and signs in too.
	if code, _ := h.do(t, "PUT", fmt.Sprintf("/api/users/%d", id), map[string]any{"role": "editor", "email": "not-an-email"}); code != http.StatusBadRequest {
		t.Fatalf("bad email: %d", code)
	}
	if code, _ := h.do(t, "PUT", fmt.Sprintf("/api/users/%d", id), map[string]any{"role": "editor", "email": "anna@example.com"}); code != http.StatusNoContent {
		t.Fatalf("set email: %d", code)
	}
	if code, _ := (&testHub{Server: h.Server, client: newClient()}).do(t, "POST", "/api/auth/login", map[string]any{"login": "anna@example.com", "password": "temporary-9"}); code != 200 {
		t.Fatalf("login by email: %d", code)
	}
}

func TestAPIKeys(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	code, out := h.do(t, "POST", "/api/api-keys", map[string]any{"name": "grafana", "role": "viewer"})
	if code != http.StatusCreated {
		t.Fatalf("create key: %d %v", code, out)
	}
	key := out["token"].(string)
	if !strings.HasPrefix(key, "mdk_") {
		t.Fatalf("key %q", key)
	}
	if code, _ := h.bearer(t, key, "GET", "/api/monitors", nil); code != 200 {
		t.Fatalf("read with key: %d", code)
	}
	// Viewer key: no writes even though the owner is admin. No CSRF needed
	// to get as far as the role check.
	if code, _ := h.bearer(t, key, "POST", "/api/monitors", map[string]any{"name": "x"}); code != http.StatusForbidden {
		t.Fatalf("viewer key wrote: %d", code)
	}
	if code, _ := h.bearer(t, key, "GET", "/api/users", nil); code != http.StatusForbidden {
		t.Fatalf("viewer key listed users: %d", code)
	}
	// Keys cannot mint keys or touch account security.
	if code, _ := h.bearer(t, key, "GET", "/api/api-keys", nil); code != http.StatusForbidden {
		t.Fatalf("key listed keys: %d", code)
	}
	code, out = h.do(t, "POST", "/api/api-keys", map[string]any{"name": "ci", "role": "editor"})
	if code != http.StatusCreated {
		t.Fatalf("editor key: %d", code)
	}
	ed := out["token"].(string)
	if code, _ := h.bearer(t, ed, "POST", "/api/monitors", map[string]any{"name": "x", "type": "nope"}); code == http.StatusForbidden || code == http.StatusUnauthorized {
		t.Fatalf("editor key refused: %d", code)
	}
	if code, _ := h.bearer(t, "mdk_not-a-real-key", "GET", "/api/monitors", nil); code != http.StatusUnauthorized {
		t.Fatalf("bad key: %d", code)
	}
	id := int64(out["key"].(map[string]any)["id"].(float64))
	if code, _ := h.do(t, "DELETE", fmt.Sprintf("/api/api-keys/%d", id), nil); code != http.StatusNoContent {
		t.Fatalf("revoke: %d", code)
	}
	if code, _ := h.bearer(t, ed, "GET", "/api/monitors", nil); code != http.StatusUnauthorized {
		t.Fatalf("revoked key works: %d", code)
	}

	// A viewer cannot create an editor key.
	h.do(t, "POST", "/api/users", map[string]any{"email": "v@example.com", "role": "viewer", "password": "viewer-pass", "mustChangePassword": false})
	v := h.as(t, "v@example.com", "viewer-pass")
	if code, _ := v.do(t, "POST", "/api/api-keys", map[string]any{"name": "x", "role": "editor"}); code != http.StatusForbidden {
		t.Fatalf("viewer made editor key: %d", code)
	}
}

func TestTwoFactorLogin(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	code, out := h.do(t, "POST", "/api/account/2fa/setup", map[string]any{})
	if code != 200 || !strings.HasPrefix(out["qr"].(string), "data:image/png;base64,") {
		t.Fatalf("setup: %d %v", code, out)
	}
	secret := out["secret"].(string)
	if code, _ := h.do(t, "POST", "/api/account/2fa/enable", map[string]string{"code": "000000"}); code != http.StatusBadRequest {
		t.Fatalf("wrong first code: %d", code)
	}
	now := time.Now()
	first, _ := auth.TOTPCode(secret, auth.TOTPStep(now)-1)
	code, out = h.do(t, "POST", "/api/account/2fa/enable", map[string]string{"code": first})
	if code != 200 {
		t.Fatalf("enable: %d %v", code, out)
	}
	recovery := out["recoveryCodes"].([]any)
	if len(recovery) != 10 {
		t.Fatalf("recovery codes: %v", recovery)
	}

	// Password alone is not enough any more.
	jar, _ := cookiejar.New(nil)
	c := &testHub{Server: h.Server, client: &http.Client{Jar: jar}}
	code, out = c.do(t, "POST", "/api/auth/login", map[string]string{"email": "admin@example.com", "password": "supersecret"})
	if code != 200 || out["totpRequired"] != true || out["csrf"] != nil {
		t.Fatalf("login step 1: %d %v", code, out)
	}
	ticket := out["ticket"].(string)
	if code, _ := c.do(t, "GET", "/api/overview", nil); code != http.StatusUnauthorized {
		t.Fatalf("half-signed-in has access: %d", code)
	}
	// The code used to enable cannot be replayed.
	if code, _ := c.do(t, "POST", "/api/auth/login/totp", map[string]string{"ticket": ticket, "code": first}); code != http.StatusUnauthorized {
		t.Fatalf("replayed code: %d", code)
	}
	cur, _ := auth.TOTPCode(secret, auth.TOTPStep(now))
	code, out = c.do(t, "POST", "/api/auth/login/totp", map[string]string{"ticket": ticket, "code": cur})
	if code != 200 || out["csrf"] == "" {
		t.Fatalf("login step 2: %d %v", code, out)
	}
	if code, _ := c.do(t, "POST", "/api/auth/login/totp", map[string]string{"ticket": ticket, "code": cur}); code != http.StatusUnauthorized {
		t.Fatalf("ticket reused: %d", code)
	}

	// A recovery code works once.
	rc := strings.ToUpper(recovery[0].(string))
	for i, want := range []int{200, http.StatusUnauthorized} {
		_, out = c.do(t, "POST", "/api/auth/login", map[string]string{"email": "admin@example.com", "password": "supersecret"})
		if code, _ := c.do(t, "POST", "/api/auth/login/totp", map[string]string{"ticket": out["ticket"].(string), "code": rc}); code != want {
			t.Fatalf("recovery use %d: %d", i, code)
		}
	}

	// Turning it off needs the password.
	if code, _ := h.do(t, "POST", "/api/account/2fa/disable", map[string]string{"password": "nope-nope"}); code != http.StatusForbidden {
		t.Fatalf("disable with wrong password: %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/account/2fa/disable", map[string]string{"password": "supersecret"}); code != http.StatusNoContent {
		t.Fatalf("disable: %d", code)
	}
	if code, out := c.do(t, "POST", "/api/auth/login", map[string]string{"email": "admin@example.com", "password": "supersecret"}); code != 200 || out["csrf"] == nil {
		t.Fatalf("login after disable: %d %v", code, out)
	}
}

// fakeIdP is a minimal OpenID Connect provider.
type fakeIdP struct {
	*httptest.Server
	email    string
	verified bool
	nonce    string
	sub      string
	secret   string
	key      *rsa.PrivateKey
	// sign overrides how ID tokens are signed.
	sign func(claims []byte) string
}

func signJWT(t *testing.T, alg jose.SignatureAlgorithm, key any, claims []byte) string {
	t.Helper()
	sg, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := sg.Sign(claims)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := sig.CompactSerialize()
	return out
}

func newFakeIdP(t *testing.T) *fakeIdP {
	p := &fakeIdP{email: "sso@example.com", verified: true, sub: "u-42", secret: "shh"}
	p.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	mux := http.NewServeMux()
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.key.PublicKey, Algorithm: "RS256", Use: "sig"}}})
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/jwks"})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "mindon" {
			http.Error(w, "bad request", 400)
			return
		}
		p.nonce = q.Get("nonce")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=abc&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		if id != "mindon" || secret != p.secret || r.FormValue("code") != "abc" || r.FormValue("code_verifier") == "" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		claims, _ := json.Marshal(map[string]any{"iss": p.URL, "aud": "mindon", "sub": p.sub, "exp": time.Now().Add(time.Minute).Unix(), "nonce": p.nonce, "email": p.email, "email_verified": p.verified, "name": "Sso User"})
		if p.sign == nil {
			p.sign = func(c []byte) string { return signJWT(t, jose.RS256, p.key, c) }
		}
		tok := p.sign(claims)
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": tok, "access_token": "at", "token_type": "Bearer"})
	})
	return p
}

func ssoLogin(t *testing.T, h *testHub) (*http.Client, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	resp, err := c.Get(h.URL + "/api/auth/sso/start")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return c, resp.Request.URL.String()
}

func TestSingleSignOn(t *testing.T) {
	idp := newFakeIdP(t)
	h := newTestHubWith(t, config.Config{OIDC: config.OIDC{Issuer: idp.URL, ClientID: "mindon", ClientSecret: "shh", Name: "Test SSO"}})
	h.setup(t)
	if _, out := h.do(t, "GET", "/api/setup", nil); out["sso"] == nil {
		t.Fatalf("setup status lacks sso: %v", out)
	}

	// Unknown email and no signup role: refused.
	c, final := ssoLogin(t, h)
	if !strings.Contains(final, "sso_error=") || !strings.Contains(final, "ask+an+admin") {
		t.Fatalf("unknown user: %s", final)
	}

	// An admin adds the person; the verified email links the identity.
	h.do(t, "POST", "/api/users", map[string]any{"email": "sso@example.com", "role": "editor", "password": "local-pass", "mustChangePassword": false})
	c, final = ssoLogin(t, h)
	if strings.Contains(final, "sso_error") {
		t.Fatalf("linked login failed: %s", final)
	}
	resp, _ := c.Get(h.URL + "/api/auth/me")
	var me meResponse
	_ = json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if me.User.Email != "sso@example.com" || me.User.Role != "editor" || !me.User.SSO {
		t.Fatalf("me: %+v", me.User)
	}

	// Once linked, the subject is what counts, even if the email changes.
	idp.email = "renamed@example.com"
	if _, final = ssoLogin(t, h); strings.Contains(final, "sso_error") {
		t.Fatalf("linked subject refused: %s", final)
	}

	// Unverified emails never link.
	idp.sub, idp.email, idp.verified = "u-99", "admin@example.com", false
	if _, final = ssoLogin(t, h); !strings.Contains(final, "verified") {
		t.Fatalf("unverified email linked: %s", final)
	}
}

func TestSingleSignOnSignup(t *testing.T) {
	idp := newFakeIdP(t)
	h := newTestHubWith(t, config.Config{OIDC: config.OIDC{Issuer: idp.URL, ClientID: "mindon", ClientSecret: "shh", SignupRole: "viewer"}})
	h.setup(t)
	c, final := ssoLogin(t, h)
	if strings.Contains(final, "sso_error") {
		t.Fatalf("signup: %s", final)
	}
	resp, _ := c.Get(h.URL + "/api/auth/me")
	var me meResponse
	_ = json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if me.User.Role != "viewer" || me.User.Name != "Sso User" {
		t.Fatalf("created user: %+v", me.User)
	}
	// A forged callback without the browser cookie is refused.
	r2, _ := http.Get(h.URL + "/api/auth/sso/callback?code=abc&state=forged")
	r2.Body.Close()
	if !strings.Contains(r2.Request.URL.String(), "sso_error") {
		t.Fatalf("forged callback: %s", r2.Request.URL)
	}
}

func TestSingleSignOnChecksSignatures(t *testing.T) {
	idp := newFakeIdP(t)
	idp.secret = strings.Repeat("client-secret-", 4)
	h := newTestHubWith(t, config.Config{OIDC: config.OIDC{Issuer: idp.URL, ClientID: "mindon", ClientSecret: idp.secret, SignupRole: "viewer"}})
	h.setup(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	pub, _ := x509.MarshalPKIXPublicKey(&idp.key.PublicKey)
	for name, sign := range map[string]func([]byte) string{
		"unsigned":    func(c []byte) string { return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(c) + "." },
		"another key": func(c []byte) string { return signJWT(t, jose.RS256, other, c) },
		"wrong secret": func(c []byte) string {
			return signJWT(t, jose.HS256, []byte("not the client secret, but long enough"), c)
		},
		"public key as secret": func(c []byte) string { return signJWT(t, jose.HS256, pub, c) },
		"changed after signing": func(c []byte) string {
			p := strings.Split(signJWT(t, jose.RS256, idp.key, c), ".")
			return p[0] + "." + base64.RawURLEncoding.EncodeToString(bytes.Replace(c, []byte("u-42"), []byte("u-43"), 1)) + "." + p[2]
		},
	} {
		idp.sign = sign
		if _, final := ssoLogin(t, h); !strings.Contains(final, "sso_error") {
			t.Errorf("%s: signed in", name)
		}
	}
	// Authentik without a signing key signs with the client secret.
	idp.sign = func(c []byte) string {
		m := hmac.New(sha256.New, []byte(idp.secret))
		in := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256"}`)) + "." + base64.RawURLEncoding.EncodeToString(c)
		m.Write([]byte(in))
		return in + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	}
	if _, final := ssoLogin(t, h); strings.Contains(final, "sso_error") {
		t.Errorf("client-secret signature refused: %s", final)
	}
}

func newClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Timeout: 10 * time.Second}
}
