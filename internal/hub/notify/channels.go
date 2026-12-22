// Package notify sends monitor and alert notifications to chat apps, push
// services, email and webhooks.
package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"text/template"
	"time"
)

// Channel types.
var Types = []string{"discord", "telegram", "ntfy", "gotify", "slack", "email", "webhook", "push", "shoutrrr"}

// Config holds every channel type's settings; each type uses a few fields.
type Config struct {
	// discord, slack
	WebhookURL string `json:"webhookUrl,omitempty"`
	Username   string `json:"username,omitempty"`
	// telegram
	BotToken string `json:"botToken,omitempty"`
	ChatID   string `json:"chatId,omitempty"`
	APIURL   string `json:"apiUrl,omitempty"` // default https://api.telegram.org
	// ntfy, gotify
	ServerURL string `json:"serverUrl,omitempty"`
	Topic     string `json:"topic,omitempty"`
	Token     string `json:"token,omitempty"`
	Priority  int    `json:"priority,omitempty"`
	// email
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Password string `json:"password,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Security string `json:"security,omitempty"` // starttls (default), tls, none
	// webhook, shoutrrr (a service URL like pushover://…)
	URL          string            `json:"url,omitempty"`
	Method       string            `json:"method,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	BodyTemplate string            `json:"bodyTemplate,omitempty"`
	ContentType  string            `json:"contentType,omitempty"`
}

// SecretFields are masked when channels are listed.
var SecretFields = []string{"webhookUrl", "botToken", "token", "password", "url", "headers"}

// Validate checks that a type's required fields are set.
func (c Config) Validate(typ string) error {
	need := func(v, name string) error {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("%s is required", name)
		}
		return nil
	}
	urlOK := func(v, name string) error {
		if err := need(v, name); err != nil {
			return err
		}
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%s must be an http(s) URL", name)
		}
		return nil
	}
	switch typ {
	case "discord", "slack":
		return urlOK(c.WebhookURL, "Webhook URL")
	case "telegram":
		return errors.Join(need(c.BotToken, "Bot token"), need(c.ChatID, "Chat ID"))
	case "ntfy":
		if c.ServerURL != "" {
			if err := urlOK(c.ServerURL, "Server URL"); err != nil {
				return err
			}
		}
		return need(c.Topic, "Topic")
	case "gotify":
		return errors.Join(urlOK(c.ServerURL, "Server URL"), need(c.Token, "App token"))
	case "email":
		if c.Security != "" && c.Security != "starttls" && c.Security != "tls" && c.Security != "none" {
			return errors.New("security must be starttls, tls or none")
		}
		return errors.Join(need(c.Host, "SMTP host"), need(c.From, "From"), need(c.To, "To"))
	case "push":
		return nil // the devices are stored on their own
	case "shoutrrr":
		return validateServiceURL(c.URL)
	case "webhook":
		if c.BodyTemplate != "" {
			if _, err := template.New("body").Funcs(funcs).Parse(c.BodyTemplate); err != nil {
				return fmt.Errorf("body template: %w", err)
			}
		}
		if c.Method != "" && c.Method != "POST" && c.Method != "PUT" && c.Method != "GET" {
			return errors.New("method must be POST, PUT or GET")
		}
		return urlOK(c.URL, "URL")
	}
	return fmt.Errorf("unknown channel type %q", typ)
}

// Message is what gets sent.
type Message struct {
	Kind    string    `json:"kind"`  // down, warn, up, test, log_alert, update
	Title   string    `json:"title"` // "api.example.com is down"
	Body    string    `json:"message"`
	Monitor string    `json:"monitor,omitempty"`
	Target  string    `json:"target,omitempty"` // URL or host checked
	Status  string    `json:"status,omitempty"` // up, down
	Link    string    `json:"link,omitempty"`   // the monitor or incident in Mindon
	Time    time.Time `json:"time"`
	// Incident is the incident this message is about (0 = none).
	Incident int64 `json:"incident,omitempty"`
	// Severity is warn or bad for incident messages.
	Severity string `json:"severity,omitempty"`
}

func (m Message) emoji() string {
	switch m.Kind {
	case "down":
		return "🔴"
	case "up":
		return "🟢"
	case "log_alert", "warn":
		return "🟠"
	case "update":
		return "📦"
	}
	return "🔔"
}

func (m Message) text() string {
	s := m.Body
	if m.Link != "" {
		s += "\n" + m.Link
	}
	return s
}

var funcs = template.FuncMap{
	"json": func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	},
}

// DefaultWebhookBody is used when a webhook has no template.
const DefaultWebhookBody = `{"kind": {{json .Kind}}, "title": {{json .Title}}, "message": {{json .Body}}, "monitor": {{json .Monitor}}, "target": {{json .Target}}, "status": {{json .Status}}, "link": {{json .Link}}, "incident": {{json .Incident}}, "severity": {{json .Severity}}, "time": {{json .Time}}}`

// Send delivers one message on one channel.
func Send(ctx context.Context, hc *http.Client, typ string, c Config, m Message) error {
	switch typ {
	case "discord":
		color := map[string]int{"down": 0xf87171, "up": 0x4ade80, "log_alert": 0xfbbf24, "warn": 0xfbbf24}[m.Kind]
		if color == 0 {
			color = 0x60a5fa
		}
		body := map[string]any{"embeds": []map[string]any{{"title": m.emoji() + " " + m.Title, "description": m.text(), "color": color, "timestamp": m.Time.UTC().Format(time.RFC3339)}}}
		if c.Username != "" {
			body["username"] = c.Username
		}
		return postJSON(ctx, hc, c.WebhookURL, nil, body)
	case "slack":
		return postJSON(ctx, hc, c.WebhookURL, nil, map[string]any{"text": m.emoji() + " *" + m.Title + "*\n" + m.text()})
	case "telegram":
		api := strings.TrimRight(c.APIURL, "/")
		if api == "" {
			api = "https://api.telegram.org"
		}
		return postJSON(ctx, hc, api+"/bot"+c.BotToken+"/sendMessage", nil, map[string]any{
			"chat_id": c.ChatID, "text": m.emoji() + " " + m.Title + "\n" + m.text(), "disable_web_page_preview": true})
	case "ntfy":
		server := strings.TrimRight(c.ServerURL, "/")
		if server == "" {
			server = "https://ntfy.sh"
		}
		h := http.Header{"Title": {m.Title}, "Tags": {map[string]string{"down": "rotating_light", "up": "white_check_mark", "log_alert": "warning", "update": "package"}[m.Kind]}}
		if c.Priority > 0 {
			h.Set("Priority", strconv.Itoa(c.Priority))
		} else if m.Kind == "down" {
			h.Set("Priority", "4")
		}
		if m.Link != "" {
			h.Set("Click", m.Link)
		}
		if c.Token != "" {
			h.Set("Authorization", "Bearer "+c.Token)
		}
		return do(ctx, hc, http.MethodPost, server+"/"+url.PathEscape(c.Topic), h, strings.NewReader(m.Body))
	case "gotify":
		prio := c.Priority
		if prio == 0 {
			prio = map[string]int{"down": 8, "log_alert": 6}[m.Kind]
			if prio == 0 {
				prio = 5
			}
		}
		u := strings.TrimRight(c.ServerURL, "/") + "/message"
		return postJSON(ctx, hc, u, http.Header{"X-Gotify-Key": {c.Token}}, map[string]any{"title": m.Title, "message": m.text(), "priority": prio})
	case "webhook":
		return sendWebhook(ctx, hc, c, m)
	case "shoutrrr":
		return sendService(ctx, c, m)
	case "email":
		return sendEmail(ctx, c, m)
	}
	return fmt.Errorf("unknown channel type %q", typ)
}

func sendWebhook(ctx context.Context, hc *http.Client, c Config, m Message) error {
	tpl := c.BodyTemplate
	if tpl == "" {
		tpl = DefaultWebhookBody
	}
	t, err := template.New("body").Funcs(funcs).Parse(tpl)
	if err != nil {
		return fmt.Errorf("body template: %w", err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, m); err != nil {
		return fmt.Errorf("body template: %w", err)
	}
	method := c.Method
	if method == "" {
		method = http.MethodPost
	}
	h := http.Header{}
	ct := c.ContentType
	if ct == "" {
		ct = "application/json"
	}
	var body io.Reader
	if method != http.MethodGet {
		h.Set("Content-Type", ct)
		body = &buf
	}
	for k, v := range c.Headers {
		h.Set(k, v)
	}
	return do(ctx, hc, method, c.URL, h, body)
}

func postJSON(ctx context.Context, hc *http.Client, u string, h http.Header, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if h == nil {
		h = http.Header{}
	}
	h.Set("Content-Type", "application/json")
	return do(ctx, hc, http.MethodPost, u, h, bytes.NewReader(b))
}

func do(ctx context.Context, hc *http.Client, method, u string, h http.Header, body io.Reader) error {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	for k, v := range h {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", "Mindon")
	res, err := hc.Do(req)
	if err != nil {
		return redact(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(snippet)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	return nil
}

// redact removes the URL (which can contain tokens) from transport errors.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s request failed: %w", ue.Op, ue.Err)
	}
	return err
}

func sendEmail(ctx context.Context, c Config, m Message) error {
	port := c.Port
	sec := c.Security
	if sec == "" {
		sec = "starttls"
	}
	if port == 0 {
		port = map[string]int{"tls": 465, "starttls": 587, "none": 25}[sec]
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(port))
	d := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	tlsCfg := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	if sec == "tls" {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect to %s: %w", addr, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		conn.Close()
		return err
	}
	defer cl.Close()
	if sec == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return errors.New("server does not offer STARTTLS (choose security: none or tls)")
		}
		if err := cl.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("starttls: %w", err)
		}
	}
	if c.Username != "" {
		if err := cl.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return fmt.Errorf("login: %w", err)
		}
	}
	if err := cl.Mail(c.From); err != nil {
		return err
	}
	to := splitAddrs(c.To)
	for _, rcpt := range to {
		if err := cl.Rcpt(rcpt); err != nil {
			return fmt.Errorf("recipient %s: %w", rcpt, err)
		}
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	msg := "From: " + c.From + "\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: " + mimeHeader(m.Title) +
		"\r\nDate: " + m.Time.Format(time.RFC1123Z) + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" +
		strings.ReplaceAll(m.text(), "\n", "\r\n") + "\r\n"
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return cl.Quit()
}

func splitAddrs(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// mimeHeader encodes non-ASCII subjects (RFC 2047).
func mimeHeader(s string) string {
	for _, r := range s {
		if r > 127 || r == '\r' || r == '\n' {
			return "=?UTF-8?B?" + base64Std(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)) + "?="
		}
	}
	return s
}
