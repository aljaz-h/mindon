package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/netguard"
)

// manifestTypes are the manifest formats we accept. Asking for the index
// types first returns the multi-platform digest, which is what Docker
// records in RepoDigests after `docker pull`.
var manifestTypes = []string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}

// Credentials returns the username and password (or token) for a registry
// host as people name it (docker.io, ghcr.io, registry.lan:5000), or empty
// strings for anonymous access.
type Credentials func(host string) (user, pass string)

// Client talks to registries over the Docker Registry HTTP API v2.
type Client struct {
	HTTP  *http.Client
	Creds Credentials
	// Insecure lists registry hosts reached over plain HTTP.
	Insecure func(host string) bool

	mu     sync.Mutex
	tokens map[string]token // registry|scope -> bearer token
}

type token struct {
	value   string
	expires time.Time
}

// New returns a client with sane timeouts that never dials cloud metadata.
func New(creds Credentials) *Client {
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         netguard.Dialer().DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Client{HTTP: &http.Client{Transport: tr, Timeout: 30 * time.Second}, Creds: creds, tokens: map[string]token{}}
}

// Error is a registry answer that explains why a lookup failed.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

// IsAuth reports whether err means the registry wants (other) credentials.
func IsAuth(err error) bool {
	var e *Error
	return errors.As(err, &e) && (e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden)
}

func (c *Client) base(r Ref) string {
	scheme := "https"
	if c.Insecure != nil && c.Insecure(r.Host()) {
		scheme = "http"
	}
	return scheme + "://" + r.Registry + "/v2/"
}

// Digest returns the registry's current digest for the reference's tag.
// It uses HEAD, which Docker Hub does not count against pull limits.
func (c *Client) Digest(ctx context.Context, r Ref) (string, error) {
	if r.Digest != "" {
		return "", ErrPinned
	}
	u := c.base(r) + r.Repo + "/manifests/" + url.PathEscape(r.Tag)
	resp, err := c.do(ctx, r, http.MethodHead, u, strings.Join(manifestTypes, ", "))
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if d := resp.Header.Get("Docker-Content-Digest"); d != "" {
		return d, nil
	}
	// A few registries omit the header on HEAD: hash the manifest instead.
	resp, err = c.do(ctx, r, http.MethodGet, u, strings.Join(manifestTypes, ", "))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if d := resp.Header.Get("Docker-Content-Digest"); d != "" {
		return d, nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(resp.Body, 4<<20)); err != nil {
		return "", fmt.Errorf("read manifest: %w", err)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// manifest covers both index and image manifests.
type manifest struct {
	MediaType string `json:"mediaType"`
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
			Variant      string `json:"variant"`
		} `json:"platform"`
	} `json:"manifests"`
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
}

// Version reads the org.opencontainers.image.version label of the image at
// digest for one platform (arch like amd64, arm64, arm/v7). It costs up to
// three requests, two of which Docker Hub counts as pulls, so call it only
// for digests that are new.
func (c *Client) Version(ctx context.Context, r Ref, digest, arch string) (string, error) {
	m, err := c.manifest(ctx, r, digest)
	if err != nil {
		return "", err
	}
	if len(m.Manifests) > 0 {
		want, variant, _ := strings.Cut(arch, "/")
		pick := ""
		for _, e := range m.Manifests {
			if e.Platform.OS == "linux" && e.Platform.Architecture == want && (variant == "" || e.Platform.Variant == variant) {
				pick = e.Digest
				break
			}
		}
		if pick == "" {
			return "", fmt.Errorf("no linux/%s image in %s", arch, r.Short())
		}
		if m, err = c.manifest(ctx, r, pick); err != nil {
			return "", err
		}
	}
	if m.Config.Digest == "" {
		return "", errors.New("manifest has no config")
	}
	resp, err := c.do(ctx, r, http.MethodGet, c.base(r)+r.Repo+"/blobs/"+m.Config.Digest, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var cfg struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&cfg); err != nil {
		return "", fmt.Errorf("read image config: %w", err)
	}
	return cfg.Config.Labels["org.opencontainers.image.version"], nil
}

func (c *Client) manifest(ctx context.Context, r Ref, digest string) (manifest, error) {
	var m manifest
	resp, err := c.do(ctx, r, http.MethodGet, c.base(r)+r.Repo+"/manifests/"+digest, strings.Join(manifestTypes, ", "))
	if err != nil {
		return m, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&m); err != nil {
		return m, fmt.Errorf("read manifest: %w", err)
	}
	return m, nil
}

// do sends a request, answering one authentication challenge (Bearer token
// or Basic) if the registry asks for it.
func (c *Client) do(ctx context.Context, r Ref, method, u, accept string) (*http.Response, error) {
	scope := "repository:" + r.Repo + ":pull"
	key := r.Registry + "|" + scope
	send := func(auth string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		req.Header.Set("User-Agent", "mindon")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		return c.HTTP.Do(req)
	}
	auth := ""
	c.mu.Lock()
	if t, ok := c.tokens[key]; ok && time.Now().Before(t.expires) {
		auth = t.value
	}
	c.mu.Unlock()
	resp, err := send(auth)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.Host(), err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		resp.Body.Close()
		auth, ttl, err := c.answer(ctx, r, challenge, scope)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		c.tokens[key] = token{value: auth, expires: time.Now().Add(ttl)}
		c.mu.Unlock()
		if resp, err = send(auth); err != nil {
			return nil, fmt.Errorf("%s: %w", r.Host(), err)
		}
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, statusError(r, resp)
	}
	return resp, nil
}

func statusError(r Ref, resp *http.Response) error {
	msg := fmt.Sprintf("%s answered %s", r.Host(), resp.Status)
	switch resp.StatusCode {
	case http.StatusNotFound:
		msg = r.Short() + " not found on " + r.Host()
	case http.StatusUnauthorized, http.StatusForbidden:
		msg = r.Host() + " refused access to " + r.Short() + ": private image? Add credentials in Settings → Updates"
	case http.StatusTooManyRequests:
		msg = r.Host() + " rate limit reached: try later, or add credentials"
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return &Error{Status: resp.StatusCode, Msg: msg}
	}
	var body struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&body) == nil && len(body.Errors) > 0 && resp.StatusCode != http.StatusNotFound &&
		resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		msg += ": " + body.Errors[0].Message
	}
	return &Error{Status: resp.StatusCode, Msg: msg}
}

// answer turns a WWW-Authenticate challenge into an Authorization header.
func (c *Client) answer(ctx context.Context, r Ref, challenge, scope string) (string, time.Duration, error) {
	user, pass := "", ""
	if c.Creds != nil {
		user, pass = c.Creds(r.Host())
	}
	scheme, params := parseChallenge(challenge)
	switch strings.ToLower(scheme) {
	case "basic":
		if user == "" && pass == "" {
			return "", 0, &Error{Status: http.StatusUnauthorized, Msg: r.Host() + " needs a username and password: add them in Settings → Updates"}
		}
		req, _ := http.NewRequest(http.MethodGet, "http://x", nil)
		req.SetBasicAuth(user, pass)
		return req.Header.Get("Authorization"), time.Hour, nil
	case "bearer":
	default:
		return "", 0, &Error{Status: http.StatusUnauthorized, Msg: r.Host() + " asked for an unsupported sign-in (" + scheme + ")"}
	}
	realm := params["realm"]
	ru, err := url.Parse(realm)
	if err != nil || (ru.Scheme != "https" && !(ru.Scheme == "http" && c.Insecure != nil && c.Insecure(r.Host()))) {
		return "", 0, &Error{Status: http.StatusUnauthorized, Msg: r.Host() + " sent an unusable token address"}
	}
	q := ru.Query()
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	if s := params["scope"]; s != "" {
		scope = s
	}
	q.Set("scope", scope)
	ru.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ru.String(), nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "mindon")
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("%s token: %w", r.Host(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		e := statusError(r, resp)
		if resp.StatusCode == http.StatusUnauthorized && user != "" {
			e = &Error{Status: resp.StatusCode, Msg: r.Host() + " refused the saved credentials"}
		}
		return "", 0, e
	}
	var tok struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&tok); err != nil {
		return "", 0, fmt.Errorf("%s token: %w", r.Host(), err)
	}
	t := tok.Token
	if t == "" {
		t = tok.AccessToken
	}
	if t == "" {
		return "", 0, &Error{Status: http.StatusUnauthorized, Msg: r.Host() + " sent no token"}
	}
	ttl := time.Duration(tok.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	ttl -= 10 * time.Second // refresh a little early
	if ttl < 5*time.Second {
		ttl = 5 * time.Second
	}
	return "Bearer " + t, ttl, nil
}

// parseChallenge splits `Bearer realm="…",service="…",scope="…"`.
func parseChallenge(h string) (string, map[string]string) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
	params := map[string]string{}
	for rest != "" {
		rest = strings.TrimLeft(rest, " ,")
		k, v, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		k = strings.ToLower(strings.TrimSpace(k))
		if strings.HasPrefix(v, `"`) {
			end := strings.Index(v[1:], `"`)
			if end < 0 {
				params[k] = v[1:]
				break
			}
			params[k], rest = v[1:end+1], v[end+2:]
		} else {
			val, after, _ := strings.Cut(v, ",")
			params[k], rest = strings.TrimSpace(val), after
		}
	}
	return scheme, params
}
