package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aljaz-h/mindon/internal/hub/config"
)

func TestForwardedClient(t *testing.T) {
	cases := []struct {
		name, peer, xff, want string
	}{
		{"direct client can't spoof", "203.0.113.7:5000", "1.2.3.4", ""},
		{"proxy on localhost", "127.0.0.1:5000", "198.51.100.9", "198.51.100.9"},
		{"spoofed entry left of the real one", "172.18.0.2:5000", "1.2.3.4, 198.51.100.9", "198.51.100.9"},
		{"chain of private proxies", "10.0.0.2:5000", "198.51.100.9, 10.0.0.5, 172.18.0.3", "198.51.100.9"},
		{"LAN client through proxy", "127.0.0.1:5000", "192.168.1.20", "192.168.1.20"},
		{"garbage stops the walk", "127.0.0.1:5000", "198.51.100.9, not-an-ip", ""},
		{"no header", "127.0.0.1:5000", "", ""},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		r.Header.Set("X-Real-IP", "6.6.6.6")
		if got := (proxyTrust{private: true}).forwardedClient(r); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestProxyTrustSetting(t *testing.T) {
	tr, err := parseProxyTrust("10.0.0.0/8, 192.168.1.5")
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-For", "198.51.100.9")
	for peer, want := range map[string]string{"10.1.2.3:1": "198.51.100.9", "192.168.1.5:1": "198.51.100.9", "192.168.1.6:1": "", "127.0.0.1:1": ""} {
		r.RemoteAddr = peer
		if got := tr.forwardedClient(r); got != want {
			t.Errorf("peer %s: got %q want %q", peer, got, want)
		}
	}
	if none, _ := parseProxyTrust("none"); none.forwardedClient(r) != "" {
		t.Error("none still trusts forwarded headers")
	}
	if _, err := parseProxyTrust("10.0.0.0/99"); err == nil {
		t.Error("bad CIDR accepted")
	}
}

// Cloudflare → reverse proxy → hub: the visitor is found behind Cloudflare's
// edge, and a forged entry from someone skipping Cloudflare is not believed.
func TestProxyTrustCloudflare(t *testing.T) {
	tr, err := parseProxyTrust("cloudflare")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, xff, want string }{
		{"through cloudflare", "198.51.100.7, 172.70.1.2", "198.51.100.7"},
		{"cloudflare over ipv6", "198.51.100.7, 2a06:98c0:3600::103", "198.51.100.7"},
		{"bypassing cloudflare with a forged entry", "198.51.100.7, 203.0.113.66", "203.0.113.66"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "172.18.0.5:443" // the reverse proxy on the Docker network
		r.Header.Set("X-Forwarded-For", c.xff)
		if got := tr.forwardedClient(r); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// Without the setting the edge address is the client, as before.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "172.18.0.5:443"
	r.Header.Set("X-Forwarded-For", "198.51.100.7, 172.70.1.2")
	if got := (proxyTrust{private: true}).forwardedClient(r); got != "172.70.1.2" {
		t.Errorf("default trust: got %q", got)
	}
}

// With no trusted proxies, a spoofed X-Forwarded-For must not reset the
// per-address login limit.
func TestLoginLimitIgnoresSpoofedForwardedFor(t *testing.T) {
	h := newTestHubWith(t, config.Config{TrustedProxies: "none"})
	h.setup(t)
	if n := wrongLogins(t, h, 15, true); n > 10 {
		t.Fatalf("%d wrong passwords before the limit", n)
	}
}

// Even when every attempt seems to come from a new address (a botnet, or a
// trusted proxy passing spoofed headers), one account gets a bounded number
// of guesses.
func TestLoginLimitPerAccount(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	if n := wrongLogins(t, h, 40, true); n != 30 {
		t.Fatalf("%d wrong passwords before the account limit, want 30", n)
	}
}

// wrongLogins tries up to max wrong passwords and returns how many were
// refused as wrong before one was rate limited.
func wrongLogins(t *testing.T, h *testHub, max int, rotate bool) int {
	t.Helper()
	for i := 0; i < max; i++ {
		req, _ := http.NewRequest("POST", h.URL+"/api/auth/login", strings.NewReader(`{"email":"admin@example.com","password":"wrong-password"}`))
		req.Header.Set("Content-Type", "application/json")
		if rotate {
			req.Header.Set("X-Forwarded-For", "203.0.113."+itoa(int64(i)))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			return i
		}
	}
	return max
}

func TestSetupCodeRequired(t *testing.T) {
	h := newTestHubWith(t, config.Config{}, func(s *Server) { s.SetupCode = "abcd-efgh-jkmn" })
	if _, out := h.do(t, "GET", "/api/setup", nil); out["setupCodeRequired"] != true {
		t.Fatalf("setup status: %v", out)
	}
	body := map[string]string{"email": "admin@example.com", "password": "supersecret"}
	if code, _ := h.do(t, "POST", "/api/setup", body); code != http.StatusForbidden {
		t.Fatalf("setup without code: %d", code)
	}
	body["setupCode"] = "abcd-efgh-jkmx"
	if code, _ := h.do(t, "POST", "/api/setup", body); code != http.StatusForbidden {
		t.Fatalf("setup with wrong code: %d", code)
	}
	body["setupCode"] = " ABCD EFGH JKMN "
	code, out := h.do(t, "POST", "/api/setup", body)
	if code != http.StatusCreated {
		t.Fatalf("setup with code: %d %v", code, out)
	}
	if _, out := h.do(t, "GET", "/api/setup", nil); out["setupCodeRequired"] != false || out["needsSetup"] != false {
		t.Fatalf("status after setup: %v", out)
	}
}

func TestSingleSignOnNeedsTLS(t *testing.T) {
	for u, want := range map[string]bool{
		"https://auth.example.com":           true,
		"http://auth.example.com":            false,
		"http://127.0.0.1:9000":              true,
		"http://localhost:9000/realms/x":     true,
		"http://192.168.1.10/application/o/": false,
		"ftp://auth.example.com":             false,
	} {
		if got := secureURL(u); got != want {
			t.Errorf("%s: got %v", u, got)
		}
	}
}
