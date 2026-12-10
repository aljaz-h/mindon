package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseRef(t *testing.T) {
	cases := map[string]string{
		"nginx":                            "registry-1.docker.io/library/nginx:latest",
		"nginx:1.27":                       "registry-1.docker.io/library/nginx:1.27",
		"docker.io/linuxserver/plex":       "registry-1.docker.io/linuxserver/plex:latest",
		"ghcr.io/Owner/App:v2":             "ghcr.io/owner/app:v2",
		"localhost:5000/app":               "localhost:5000/app:latest",
		"registry.lan:5000/team/app:1.0":   "registry.lan:5000/team/app:1.0",
		"redis@sha256:abc":                 "registry-1.docker.io/library/redis@sha256:abc",
		"quay.io/prometheus/node-exporter": "quay.io/prometheus/node-exporter:latest",
	}
	for in, want := range cases {
		r, err := ParseRef(in)
		if err != nil || r.String() != want {
			t.Errorf("ParseRef(%q) = %q, %v; want %q", in, r.String(), err, want)
		}
	}
	for _, bad := range []string{"", "sha256:0123", "a b"} {
		if _, err := ParseRef(bad); err == nil {
			t.Errorf("ParseRef(%q) accepted", bad)
		}
	}
	r, _ := ParseRef("nginx:1.27")
	if r.Short() != "nginx:1.27" || r.Host() != "docker.io" {
		t.Errorf("short %q host %q", r.Short(), r.Host())
	}
	if !HasDigest([]string{"nginx@sha256:aaa", "other/x@sha256:bbb"}, r, "sha256:aaa") || HasDigest([]string{"other/x@sha256:aaa"}, r, "sha256:aaa") {
		t.Error("HasDigest")
	}
	if LocalDigest([]string{"docker.io/library/nginx@sha256:aaa"}, r) != "sha256:aaa" {
		t.Error("LocalDigest")
	}
}

func TestChallenge(t *testing.T) {
	s, p := parseChallenge(`Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/nginx:pull"`)
	if s != "Bearer" || p["realm"] != "https://auth.docker.io/token" || p["service"] != "registry.docker.io" || p["scope"] != "repository:library/nginx:pull" {
		t.Fatalf("%s %v", s, p)
	}
	s, p = parseChallenge(`Basic realm=registry`)
	if s != "Basic" || p["realm"] != "registry" {
		t.Fatalf("%s %v", s, p)
	}
}

// fakeRegistry serves one image (team/app:1.0, an index with an amd64
// manifest) behind a token service that wants the given credentials.
type fakeRegistry struct {
	srv          *httptest.Server
	digest       string
	user, pass   string
	tokens, gets atomic.Int32
}

func newFakeRegistry(t *testing.T, user, pass string) *fakeRegistry {
	f := &fakeRegistry{digest: "sha256:1111", user: user, pass: pass}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		u, p, _ := r.BasicAuth()
		if f.user != "" && (u != f.user || p != f.pass) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("scope") != "repository:team/app:pull" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.tokens.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok", "expires_in": 300})
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+f.srv.URL+`/token",service="fake"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet {
			f.gets.Add(1)
		}
		switch r.URL.Path {
		case "/v2/team/app/manifests/1.0", "/v2/team/app/manifests/" + f.digest:
			if !strings.Contains(r.Header.Get("Accept"), "image.index") {
				w.WriteHeader(http.StatusNotAcceptable)
				return
			}
			w.Header().Set("Docker-Content-Digest", f.digest)
			_, _ = w.Write([]byte(`{"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[
				{"digest":"sha256:arm","platform":{"os":"linux","architecture":"arm64"}},
				{"digest":"sha256:amd","platform":{"os":"linux","architecture":"amd64"}}]}`))
		case "/v2/team/app/manifests/sha256:amd":
			_, _ = w.Write([]byte(`{"config":{"digest":"sha256:cfg"}}`))
		case "/v2/team/app/blobs/sha256:cfg":
			_, _ = w.Write([]byte(`{"config":{"Labels":{"org.opencontainers.image.version":"1.0.3"}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[{"code":"MANIFEST_UNKNOWN","message":"manifest unknown"}]}`))
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRegistry) client(user, pass string) (*Client, Ref) {
	host := strings.TrimPrefix(f.srv.URL, "http://")
	c := New(func(h string) (string, string) {
		if h == host {
			return user, pass
		}
		return "", ""
	})
	c.Insecure = func(h string) bool { return h == host }
	r, _ := ParseRef(host + "/team/app:1.0")
	return c, r
}

func TestDigestAndVersion(t *testing.T) {
	f := newFakeRegistry(t, "", "")
	c, r := f.client("", "")
	ctx := context.Background()
	d, err := c.Digest(ctx, r)
	if err != nil || d != "sha256:1111" {
		t.Fatalf("digest %q %v", d, err)
	}
	if f.gets.Load() != 0 {
		t.Fatalf("digest used %d GETs, want HEAD only", f.gets.Load())
	}
	if _, err := c.Digest(ctx, r); err != nil || f.tokens.Load() != 1 {
		t.Fatalf("token not reused: %d tokens, %v", f.tokens.Load(), err)
	}
	v, err := c.Version(ctx, r, d, "amd64")
	if err != nil || v != "1.0.3" {
		t.Fatalf("version %q %v", v, err)
	}
	if _, err := c.Version(ctx, r, d, "arm/v7"); err == nil {
		t.Fatal("arm/v7 found in an index without it")
	}
	missing := r
	missing.Tag = "9.9"
	if _, err := c.Digest(ctx, missing); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing tag: %v", err)
	}
	pinned := r
	pinned.Digest = "sha256:x"
	if _, err := c.Digest(ctx, pinned); err != ErrPinned {
		t.Fatalf("pinned: %v", err)
	}
}

func TestPrivateRegistryCredentials(t *testing.T) {
	f := newFakeRegistry(t, "me", "secret")
	ctx := context.Background()
	c, r := f.client("", "")
	if _, err := c.Digest(ctx, r); !IsAuth(err) {
		t.Fatalf("anonymous: %v", err)
	}
	c, _ = f.client("me", "wrong")
	if _, err := c.Digest(ctx, r); !IsAuth(err) || !strings.Contains(err.Error(), "refused the saved credentials") {
		t.Fatalf("wrong password: %v", err)
	}
	c, _ = f.client("me", "secret")
	if d, err := c.Digest(ctx, r); err != nil || d != f.digest {
		t.Fatalf("with credentials: %q %v", d, err)
	}
}

func TestTokenRealmMustBeHTTPS(t *testing.T) {
	var tokenAsked atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokenAsked.Store(true)
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="http://`+r.Host+`/token"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	c := New(func(string) (string, string) { return "me", "secret" })
	c.HTTP = srv.Client()
	r, _ := ParseRef(u.Host + "/a:1")
	_, err := c.Digest(context.Background(), r)
	if err == nil || !strings.Contains(err.Error(), "unusable token address") || tokenAsked.Load() {
		t.Fatalf("credentials offered to a plain-HTTP token address: %v", err)
	}
}
