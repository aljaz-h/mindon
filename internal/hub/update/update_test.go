package update

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.5.0", "0.4.0", true},
		{"0.5.0", "0.5.0-dev", true},
		{"0.5.0-dev", "0.5.0", false},
		{"0.5.0", "0.5.0", false},
		{"v1.0.0", "0.9.9", true},
		{"0.10.0", "0.9.0", true},
		{"0.4.1", "0.5.0-dev · built-in", false},
		{"dev", "0.1.0", false},
		{"0.5.1", "0.5.1+edge.abc1234", false},
		{"0.5.2", "0.5.1+edge.abc1234", true},
		{"0.5.1+edge.abc1234", "0.5.0", true},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestCheckAndAgent(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.6.0", "html_url": "https://example.com/rel", "assets": []map[string]string{
			{"name": "mindon-agent_linux_arm64", "browser_download_url": srv.URL + "/bin"},
			{"name": "SHA256SUMS", "browser_download_url": srv.URL + "/sums"},
		}})
	})
	mux.HandleFunc("/sums", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Repeat("cd", 32)+"  mindon_linux_amd64\n"+sum+"  mindon-agent_linux_arm64\n")
	})
	c := New("0.5.0", true, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.URL = srv.URL + "/latest"
	if c.Info().Latest != nil {
		t.Fatal("latest before check")
	}
	ab, err := c.Agent(context.Background(), "arm64") // checks on demand
	if err != nil || ab.SHA256 != sum || ab.Version != "0.6.0" || ab.URL != srv.URL+"/bin" {
		t.Fatalf("agent: %+v %v", ab, err)
	}
	if in := c.Info(); !in.Newer || in.Latest.Version != "0.6.0" {
		t.Fatalf("info: %+v", in)
	}
	if _, err := c.Agent(context.Background(), "armv7"); err == nil {
		t.Fatal("missing arch found")
	}
	off := New("0.5.0", true, slog.New(slog.NewTextHandler(io.Discard, nil)))
	off.URL = "http://127.0.0.1:1/nothing"
	if _, err := off.Agent(context.Background(), "amd64"); err != ErrNoRelease {
		t.Fatalf("offline: %v", err)
	}
}
