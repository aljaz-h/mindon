package monitor

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func check(t *testing.T, typ string, c Config) Result {
	t.Helper()
	if err := c.Validate(typ); err != nil {
		t.Fatalf("validate: %v", err)
	}
	return (&Checker{}).Check(context.Background(), Spec{Type: typ, Config: c, Timeout: 3 * time.Second})
}

func TestHTTPChecks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			_, _ = w.Write([]byte(`{"data":{"items":[{"status":"ok","n":3}]}}`))
		case "/auth":
			if u, p, ok := r.BasicAuth(); !ok || u != "a" || p != "b" {
				w.WriteHeader(http.StatusUnauthorized)
			}
		case "/hdr":
			if r.Header.Get("X-Key") != "k" || r.Method != http.MethodPost {
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/moved":
			http.Redirect(w, r, "/json", http.StatusFound)
		case "/slow":
			time.Sleep(2 * time.Second)
		default:
			http.Error(w, "nope", http.StatusNotFound)
		}
	}))
	defer srv.Close()
	cases := []struct {
		name string
		c    Config
		ok   bool
		msg  string
	}{
		{"status ok", Config{URL: srv.URL + "/json"}, true, "HTTP 200"},
		{"404", Config{URL: srv.URL + "/x"}, false, "HTTP 404 Not Found"},
		{"404 accepted", Config{URL: srv.URL + "/x", AcceptedCodes: "200-299, 404"}, true, ""},
		{"keyword present", Config{URL: srv.URL + "/json", Keyword: `"ok"`}, true, ""},
		{"keyword missing", Config{URL: srv.URL + "/json", Keyword: "banana"}, false, "missing"},
		{"keyword inverted", Config{URL: srv.URL + "/json", Keyword: "ok", KeywordInvert: true}, false, "but found"},
		{"json query", Config{URL: srv.URL + "/json", JSONPath: "$.data.items[0].status", JSONExpected: "ok"}, true, ""},
		{"json number", Config{URL: srv.URL + "/json", JSONPath: "data.items.0.n", JSONExpected: "3"}, true, ""},
		{"json mismatch", Config{URL: srv.URL + "/json", JSONPath: "data.items.0.status", JSONExpected: "down"}, false, `expected "down"`},
		{"json missing", Config{URL: srv.URL + "/json", JSONPath: "data.nope"}, false, "not found"},
		{"basic auth", Config{URL: srv.URL + "/auth", AuthType: "basic", AuthUser: "a", AuthPass: "b"}, true, ""},
		{"basic auth wrong", Config{URL: srv.URL + "/auth", AuthType: "basic", AuthUser: "a", AuthPass: "x"}, false, "401"},
		{"method + headers", Config{URL: srv.URL + "/hdr", Method: "POST", Headers: map[string]string{"X-Key": "k"}, Body: "{}"}, true, ""},
		{"redirect followed", Config{URL: srv.URL + "/moved", Keyword: "items"}, true, ""},
		{"redirect not followed", Config{URL: srv.URL + "/moved", NoRedirects: true, AcceptedCodes: "200"}, false, "302"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := check(t, "http", tc.c)
			if r.OK != tc.ok || !strings.Contains(r.Msg, tc.msg) {
				t.Fatalf("got ok=%v msg=%q", r.OK, r.Msg)
			}
			if r.LatencyMS == nil {
				t.Fatal("no latency")
			}
		})
	}
	r := (&Checker{}).Check(context.Background(), Spec{Type: "http", Config: Config{URL: srv.URL + "/slow"}, Timeout: 300 * time.Millisecond})
	if r.OK || r.Msg != "timed out" {
		t.Fatalf("timeout: %+v", r)
	}
}

func TestTLSAndSSL(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	// Self-signed: an error unless ignored, and the expiry is recorded.
	if r := check(t, "http", Config{URL: srv.URL}); r.OK || !strings.Contains(r.Msg, "certificate") {
		t.Fatalf("self-signed: %+v", r)
	}
	r := check(t, "http", Config{URL: srv.URL, IgnoreTLS: true})
	if !r.OK || r.CertExpires == 0 {
		t.Fatalf("ignore tls: %+v", r)
	}
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	p, _ := strconv.Atoi(port)
	if r := check(t, "ssl", Config{Host: host, Port: p}); r.OK || !strings.Contains(r.Msg, "certificate") {
		t.Fatalf("ssl self-signed: %+v", r)
	}
	exp := time.Now().Add(5 * 24 * time.Hour)
	if r := expiryResult(exp, 14, "certificate", nil); r.OK || !strings.Contains(r.Msg, "expires in") {
		t.Fatalf("expiring: %+v", r)
	}
	if r := expiryResult(time.Now().Add(60*24*time.Hour), 14, "certificate", nil); !r.OK {
		t.Fatalf("valid: %+v", r)
	}
	if r := expiryResult(time.Now().Add(-time.Hour), 14, "certificate", nil); r.OK || !strings.Contains(r.Msg, "expired") {
		t.Fatalf("expired: %+v", r)
	}
}

func TestTCPAndDNSAndDocker(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	if r := check(t, "tcp", Config{Host: "127.0.0.1", Port: port}); !r.OK {
		t.Fatalf("open port: %+v", r)
	}
	l.Close()
	if r := check(t, "tcp", Config{Host: "127.0.0.1", Port: port}); r.OK {
		t.Fatalf("closed port: %+v", r)
	}
	if r := check(t, "dns", Config{Host: "localhost", RecordType: "A", Expected: "127.0.0.1"}); !r.OK {
		t.Fatalf("dns localhost: %+v", r)
	}
	if r := check(t, "dns", Config{Host: "localhost", Expected: "10.9.9.9"}); r.OK {
		t.Fatalf("dns expected mismatch: %+v", r)
	}
	c := &Checker{Containers: func(sys, name string) (string, string, bool, bool) {
		switch name {
		case "web":
			return "running", "healthy", true, true
		case "sick":
			return "running", "unhealthy", true, true
		case "dead":
			return "exited", "", true, true
		}
		return "", "", false, sys != "off"
	}}
	for _, tc := range []struct {
		sys, name string
		healthy   bool
		ok        bool
		msg       string
	}{
		{"s", "web", true, true, "running, healthy"},
		{"s", "sick", true, false, "unhealthy"},
		{"s", "sick", false, true, "running"},
		{"s", "dead", false, false, "exited"},
		{"s", "gone", false, false, "not found"},
		{"off", "web2", false, false, "offline"},
	} {
		r := c.Check(context.Background(), Spec{Type: "docker", SystemID: tc.sys, ContainerName: tc.name, Config: Config{RequireHealthy: tc.healthy}, Timeout: time.Second})
		if r.OK != tc.ok || !strings.Contains(r.Msg, tc.msg) {
			t.Fatalf("%s: %+v", tc.name, r)
		}
	}
}

func TestDomainRDAP(t *testing.T) {
	calls := 0
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/domain/example.com" {
			http.NotFound(w, r)
			return
		}
		exp := time.Now().Add(200 * 24 * time.Hour).UTC().Format(time.RFC3339)
		_ = json.NewEncoder(w).Encode(map[string]any{"events": []map[string]string{{"eventAction": "registration", "eventDate": "2001-01-01T00:00:00Z"}, {"eventAction": "expiration", "eventDate": exp}}})
	}))
	defer rdap.Close()
	c := &Checker{RDAPBase: rdap.URL}
	for range 2 {
		r := c.Check(context.Background(), Spec{Type: "domain", Config: Config{Host: "example.com"}, Timeout: time.Second})
		if !r.OK || !strings.Contains(r.Msg, "domain valid for 19") {
			t.Fatalf("domain: %+v", r)
		}
	}
	if calls != 1 {
		t.Fatalf("RDAP called %d times, want 1 (cached)", calls)
	}
	if r := c.Check(context.Background(), Spec{Type: "domain", Config: Config{Host: "missing.org"}, Timeout: time.Second}); r.OK {
		t.Fatalf("missing: %+v", r)
	}
}

func TestValidate(t *testing.T) {
	bad := map[string]Config{
		"http":   {URL: "ftp://x"},
		"tcp":    {Host: "x", Port: 70000},
		"dns":    {Host: "x", RecordType: "SRV"},
		"domain": {Host: "https://x.com"},
	}
	for typ, c := range bad {
		if c.Validate(typ) == nil {
			t.Errorf("%s: %+v should be invalid", typ, c)
		}
	}
	if (Config{URL: "https://x", AcceptedCodes: "200-299,abc"}).Validate("http") == nil {
		t.Error("bad codes accepted")
	}
	if (Config{Host: "x", Resolver: "dns.google"}).Validate("dns") == nil {
		t.Error("resolver must be an IP")
	}
}

func TestPingLoopback(t *testing.T) {
	r := check(t, "ping", Config{Host: "127.0.0.1"})
	if !r.OK && strings.Contains(r.Msg, "not permitted") {
		t.Skip(r.Msg)
	}
	if !r.OK || r.LatencyMS == nil {
		t.Fatalf("ping: %+v", r)
	}
}
