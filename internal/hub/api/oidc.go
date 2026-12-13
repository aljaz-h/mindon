package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/config"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// oidcClient signs people in with an OpenID Connect provider (Authentik,
// Authelia, Keycloak, Google, …) using the authorization code flow with
// PKCE. The ID token comes straight from the token endpoint over TLS, which
// OpenID Connect Core §3.1.3.7 accepts in place of a signature check; the
// issuer, audience, expiry and nonce are still verified.
type oidcClient struct {
	cfg  config.OIDC
	http *http.Client

	mu      sync.Mutex
	meta    *oidcMeta
	fetched time.Time
	flows   map[string]oidcFlow
}

type oidcMeta struct {
	Issuer   string `json:"issuer"`
	AuthURL  string `json:"authorization_endpoint"`
	TokenURL string `json:"token_endpoint"`
	UserInfo string `json:"userinfo_endpoint"`
}

type oidcFlow struct {
	nonce    string
	verifier string
	expires  time.Time
}

const (
	oidcCookie  = "mindon_sso"
	oidcFlowTTL = 10 * time.Minute
)

func newOIDC(cfg config.OIDC) *oidcClient {
	if !cfg.Enabled() {
		return nil
	}
	return &oidcClient{cfg: cfg, http: &http.Client{Timeout: 15 * time.Second}, flows: map[string]oidcFlow{}}
}

// discover reads the provider's metadata, cached for an hour. Failures are
// not cached, so a provider that was down at start works once it is up.
func (o *oidcClient) discover(ctx context.Context) (*oidcMeta, error) {
	o.mu.Lock()
	if o.meta != nil && time.Since(o.fetched) < time.Hour {
		m := o.meta
		o.mu.Unlock()
		return m, nil
	}
	o.mu.Unlock()
	var m oidcMeta
	if err := o.getJSON(ctx, o.cfg.Issuer+"/.well-known/openid-configuration", "", &m); err != nil {
		return nil, fmt.Errorf("read provider settings: %w", err)
	}
	if m.AuthURL == "" || m.TokenURL == "" {
		return nil, errors.New("provider settings lack authorization or token endpoint")
	}
	// The ID token's signature is not checked because it comes straight
	// from the token endpoint over TLS; without TLS that trust is gone.
	for _, u := range []string{o.cfg.Issuer, m.TokenURL} {
		if !secureURL(u) {
			return nil, fmt.Errorf("%s must use https", u)
		}
	}
	if strings.TrimRight(m.Issuer, "/") != o.cfg.Issuer {
		return nil, fmt.Errorf("provider says its issuer is %q, not %q", m.Issuer, o.cfg.Issuer)
	}
	o.mu.Lock()
	o.meta, o.fetched = &m, time.Now()
	o.mu.Unlock()
	return &m, nil
}

func (o *oidcClient) getJSON(ctx context.Context, u, bearer string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := o.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *Server) oidcRedirectURI(r *http.Request) string {
	return s.hubURL(r) + "/api/auth/sso/callback"
}

// ssoStart sends the browser to the provider.
func (s *Server) ssoStart(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		writeError(w, http.StatusNotFound, "single sign-on is not configured")
		return
	}
	meta, err := s.oidc.discover(r.Context())
	if err != nil {
		s.Log.Warn("single sign-on", "err", err)
		ssoFail(w, r, "the sign-on provider could not be reached")
		return
	}
	state, nonce, verifier := auth.NewToken(""), auth.NewToken(""), auth.NewToken("")
	o := s.oidc
	o.mu.Lock()
	for k, f := range o.flows {
		if time.Now().After(f.expires) {
			delete(o.flows, k)
		}
	}
	if len(o.flows) > 1000 {
		o.mu.Unlock()
		ssoFail(w, r, "too many sign-ins in progress: try again in a few minutes")
		return
	}
	o.flows[state] = oidcFlow{nonce: nonce, verifier: verifier, expires: time.Now().Add(oidcFlowTTL)}
	o.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: state, Path: "/api/auth/sso", MaxAge: int(oidcFlowTTL.Seconds()),
		HttpOnly: true, Secure: requestIsTLS(r), SameSite: http.SameSiteLaxMode})
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {o.cfg.ClientID},
		"redirect_uri":          {s.oidcRedirectURI(r)},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	sep := "?"
	if strings.Contains(meta.AuthURL, "?") {
		sep = "&"
	}
	http.Redirect(w, r, meta.AuthURL+sep+q.Encode(), http.StatusFound)
}

// ssoFail returns to the sign-in page with a message.
func ssoFail(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/?sso_error="+url.QueryEscape(msg), http.StatusFound)
}

type idClaims struct {
	Iss           string          `json:"iss"`
	Sub           string          `json:"sub"`
	Aud           json.RawMessage `json:"aud"`
	Exp           int64           `json:"exp"`
	Nonce         string          `json:"nonce"`
	Email         string          `json:"email"`
	EmailVerified any             `json:"email_verified"`
	Name          string          `json:"name"`
}

func (c idClaims) hasAudience(id string) bool {
	var one string
	if json.Unmarshal(c.Aud, &one) == nil {
		return one == id
	}
	var many []string
	if json.Unmarshal(c.Aud, &many) == nil {
		for _, a := range many {
			if a == id {
				return true
			}
		}
	}
	return false
}

// verified reads email_verified, which some providers send as a string.
func (c idClaims) verified() bool {
	switch v := c.EmailVerified.(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

// ssoCallback finishes the flow: code → tokens → user → session.
func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		writeError(w, http.StatusNotFound, "single sign-on is not configured")
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		ssoFail(w, r, "the provider refused: "+truncate(firstNonEmpty(q.Get("error_description"), e), 160))
		return
	}
	state := q.Get("state")
	c, err := r.Cookie(oidcCookie)
	http.SetCookie(w, &http.Cookie{Name: oidcCookie, Value: "", Path: "/api/auth/sso", MaxAge: -1, HttpOnly: true, Secure: requestIsTLS(r), SameSite: http.SameSiteLaxMode})
	if err != nil || state == "" || c.Value != state {
		ssoFail(w, r, "this sign-in was started in another browser or expired: try again")
		return
	}
	o := s.oidc
	o.mu.Lock()
	flow, ok := o.flows[state]
	delete(o.flows, state)
	o.mu.Unlock()
	if !ok || time.Now().After(flow.expires) {
		ssoFail(w, r, "this sign-in expired: try again")
		return
	}
	claims, err := s.oidcExchange(r, q.Get("code"), flow)
	if err != nil {
		s.Log.Warn("single sign-on", "err", err)
		ssoFail(w, r, "sign-on failed: "+truncate(err.Error(), 160))
		return
	}
	u, err := s.oidcUser(r.Context(), claims)
	if err != nil {
		s.Log.Info("single sign-on refused", "email", claims.Email, "err", err)
		ssoFail(w, r, err.Error())
		return
	}
	if _, err := s.startSession(w, r, u); err != nil {
		ssoFail(w, r, "could not start session")
		return
	}
	_ = s.Store.MarkLogin(r.Context(), u.ID)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) oidcExchange(r *http.Request, code string, flow oidcFlow) (idClaims, error) {
	var claims idClaims
	o := s.oidc
	meta, err := o.discover(r.Context())
	if err != nil {
		return claims, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.oidcRedirectURI(r)}, "code_verifier": {flow.verifier}, "client_id": {o.cfg.ClientID}}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, meta.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return claims, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if o.cfg.ClientSecret != "" {
		req.SetBasicAuth(url.QueryEscape(o.cfg.ClientID), url.QueryEscape(o.cfg.ClientSecret))
	}
	resp, err := o.http.Do(req)
	if err != nil {
		return claims, fmt.Errorf("token endpoint: %w", err)
	}
	defer resp.Body.Close()
	var tok struct {
		IDToken     string `json:"id_token"`
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return claims, fmt.Errorf("token endpoint answered %s", resp.Status)
	}
	if resp.StatusCode != http.StatusOK || tok.IDToken == "" {
		return claims, fmt.Errorf("token endpoint answered %s %s", resp.Status, tok.Error)
	}
	parts := strings.Split(tok.IDToken, ".")
	if len(parts) != 3 {
		return claims, errors.New("malformed ID token")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil || json.Unmarshal(raw, &claims) != nil {
		return claims, errors.New("malformed ID token")
	}
	switch {
	case strings.TrimRight(claims.Iss, "/") != o.cfg.Issuer:
		return claims, errors.New("ID token from the wrong issuer")
	case !claims.hasAudience(o.cfg.ClientID):
		return claims, errors.New("ID token for another client")
	case time.Unix(claims.Exp, 0).Before(time.Now().Add(-time.Minute)):
		return claims, errors.New("ID token expired: check the hub's clock")
	case claims.Nonce != flow.nonce:
		return claims, errors.New("ID token nonce mismatch")
	case claims.Sub == "":
		return claims, errors.New("ID token has no subject")
	}
	// Some providers only put the email in userinfo.
	if claims.Email == "" && meta.UserInfo != "" && tok.AccessToken != "" {
		var info idClaims
		if err := o.getJSON(r.Context(), meta.UserInfo, tok.AccessToken, &info); err == nil && info.Sub == claims.Sub {
			claims.Email, claims.EmailVerified = info.Email, info.EmailVerified
			if claims.Name == "" {
				claims.Name = info.Name
			}
		}
	}
	return claims, nil
}

// oidcUser finds or creates the account for a provider identity: by linked
// subject, else by verified email (then linked), else created when signup is
// allowed.
func (s *Server) oidcUser(ctx context.Context, c idClaims) (store.User, error) {
	sub := s.oidc.cfg.Issuer + "|" + c.Sub
	if u, err := s.Store.UserByOIDC(ctx, sub); err == nil {
		return u, nil
	}
	if c.Email == "" || !c.verified() {
		return store.User{}, errors.New("the provider did not share a verified email address")
	}
	if u, err := s.Store.UserByEmail(ctx, c.Email); err == nil {
		if u.OIDCSubject != "" {
			return store.User{}, errors.New("this email is linked to another sign-on identity")
		}
		if err := s.Store.LinkOIDC(ctx, u.ID, sub); err != nil {
			return store.User{}, errors.New("could not link the account")
		}
		u.OIDCSubject, u.SSO = sub, true
		return u, nil
	}
	role := s.oidc.cfg.SignupRole
	if role == "" {
		return store.User{}, fmt.Errorf("no Mindon account for %s: ask an admin to add you", c.Email)
	}
	if n, _ := s.Store.CountUsers(ctx); n == 0 {
		return store.User{}, errors.New("create the first admin account with a password first")
	}
	u, err := s.Store.CreateUser(ctx, store.User{Username: c.Email, Email: c.Email, Name: truncate(c.Name, 80), Role: role, OIDCSubject: sub})
	if err != nil {
		return store.User{}, errors.New("could not create your account")
	}
	s.Log.Info("account created by single sign-on", "user_id", u.ID, "role", role)
	return u, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// secureURL accepts https, and plain http only to this machine (for testing).
func secureURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
