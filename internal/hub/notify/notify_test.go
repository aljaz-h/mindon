package notify

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type capture struct {
	mu   sync.Mutex
	reqs []*http.Request
	body []string
}

func (c *capture) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.reqs = append(c.reqs, r)
		c.body = append(c.body, string(b))
		c.mu.Unlock()
		if strings.Contains(r.URL.Path, "fail") {
			http.Error(w, "bad token", http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

var msg = Message{Kind: "down", Title: "api is down", Body: "HTTP 502", Monitor: "api", Target: "https://api.test", Status: "down",
	Link: "https://mindon.test/monitors/1", Time: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}

func TestSenders(t *testing.T) {
	var c capture
	srv := c.server(t)
	hc := srv.Client()
	cases := []struct {
		typ   string
		cfg   Config
		check func(r *http.Request, body string) string
	}{
		{"discord", Config{WebhookURL: srv.URL + "/discord", Username: "Mindon"}, func(r *http.Request, b string) string {
			var v struct {
				Username string `json:"username"`
				Embeds   []struct {
					Title string `json:"title"`
					Color int    `json:"color"`
				} `json:"embeds"`
			}
			_ = json.Unmarshal([]byte(b), &v)
			if v.Username != "Mindon" || len(v.Embeds) != 1 || !strings.Contains(v.Embeds[0].Title, "api is down") || v.Embeds[0].Color != 0xf87171 {
				return b
			}
			return ""
		}},
		{"slack", Config{WebhookURL: srv.URL + "/slack"}, func(_ *http.Request, b string) string {
			if !strings.Contains(b, `*api is down*`) {
				return b
			}
			return ""
		}},
		{"telegram", Config{BotToken: "123:abc", ChatID: "42", APIURL: srv.URL}, func(r *http.Request, b string) string {
			if r.URL.Path != "/bot123:abc/sendMessage" || !strings.Contains(b, `"chat_id":"42"`) {
				return r.URL.Path + " " + b
			}
			return ""
		}},
		{"ntfy", Config{ServerURL: srv.URL, Topic: "alerts", Token: "tk"}, func(r *http.Request, b string) string {
			if r.URL.Path != "/alerts" || r.Header.Get("Title") != "api is down" || r.Header.Get("Priority") != "4" ||
				r.Header.Get("Authorization") != "Bearer tk" || r.Header.Get("Click") == "" || b != "HTTP 502" {
				return r.URL.Path + " " + b
			}
			return ""
		}},
		{"gotify", Config{ServerURL: srv.URL, Token: "app"}, func(r *http.Request, b string) string {
			if r.URL.Path != "/message" || r.Header.Get("X-Gotify-Key") != "app" || !strings.Contains(b, `"priority":8`) {
				return r.URL.Path + " " + b
			}
			return ""
		}},
		{"webhook", Config{URL: srv.URL + "/hook"}, func(r *http.Request, b string) string {
			var m Message
			if err := json.Unmarshal([]byte(b), &m); err != nil || m.Title != "api is down" || m.Kind != "down" || r.Header.Get("Content-Type") != "application/json" {
				return b
			}
			return ""
		}},
		{"webhook", Config{URL: srv.URL + "/tpl", Method: "PUT", Headers: map[string]string{"X-A": "1"}, ContentType: "text/plain",
			BodyTemplate: `{{.Monitor}} went {{.Status}}: {{.Body}}`}, func(r *http.Request, b string) string {
			if r.Method != "PUT" || r.Header.Get("X-A") != "1" || b != "api went down: HTTP 502" {
				return r.Method + " " + b
			}
			return ""
		}},
	}
	for i, tc := range cases {
		if err := tc.cfg.Validate(tc.typ); err != nil {
			t.Fatalf("%s: validate: %v", tc.typ, err)
		}
		if err := Send(context.Background(), hc, tc.typ, tc.cfg, msg); err != nil {
			t.Fatalf("%s: %v", tc.typ, err)
		}
		c.mu.Lock()
		r, b := c.reqs[i], c.body[i]
		c.mu.Unlock()
		if bad := tc.check(r, b); bad != "" {
			t.Errorf("%s: unexpected request: %s", tc.typ, bad)
		}
	}
	err := Send(context.Background(), hc, "slack", Config{WebhookURL: srv.URL + "/fail"}, msg)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("error = %v", err)
	}
}

func TestValidateChannels(t *testing.T) {
	if (Config{}).Validate("discord") == nil || (Config{BotToken: "x"}).Validate("telegram") == nil ||
		(Config{URL: "https://x", BodyTemplate: "{{.Nope"}).Validate("webhook") == nil || (Config{Host: "h"}).Validate("email") == nil {
		t.Fatal("invalid configs accepted")
	}
	if err := (Config{Topic: "x"}).Validate("ntfy"); err != nil {
		t.Fatal(err)
	}
}

// A minimal SMTP server: enough of the protocol for net/smtp without TLS.
func TestEmail(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		rd := bufio.NewReader(conn)
		w := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		w("220 test")
		var data strings.Builder
		inData := false
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					w("250 ok")
					got <- data.String()
					continue
				}
				data.WriteString(line)
				continue
			}
			switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
			case strings.HasPrefix(cmd, "EHLO"):
				w("250 test")
			case cmd == "DATA":
				inData = true
				w("354 go")
			case cmd == "QUIT":
				w("221 bye")
				return
			default:
				w("250 ok")
			}
		}
	}()
	host, port, _ := net.SplitHostPort(l.Addr().String())
	p, _ := strconv.Atoi(port)
	cfg := Config{Host: host, Port: p, Security: "none", From: "mindon@test", To: "me@test, you@test"}
	if err := cfg.Validate("email"); err != nil {
		t.Fatal(err)
	}
	if err := Send(context.Background(), nil, "email", cfg, Message{Kind: "up", Title: "api is back up ✓", Body: "Back up after 3m", Time: msg.Time}); err != nil {
		t.Fatal(err)
	}
	m := <-got
	if !strings.Contains(m, "To: me@test, you@test") || !strings.Contains(m, "Subject: =?UTF-8?B?") || !strings.Contains(m, "Back up after 3m") {
		t.Fatalf("mail = %q", m)
	}
}
