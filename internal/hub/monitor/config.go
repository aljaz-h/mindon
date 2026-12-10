// Package monitor runs uptime checks on a schedule, tracks up/down state with
// retries and maintenance windows, and sends one notification per change.
package monitor

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Types are the supported monitor types.
var Types = []string{"http", "tcp", "ping", "dns", "ssl", "domain", "push", "docker"}

// Config holds every type's settings; each type uses a few fields.
type Config struct {
	// http
	URL           string            `json:"url,omitempty"`
	Method        string            `json:"method,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	Body          string            `json:"body,omitempty"`
	AuthType      string            `json:"authType,omitempty"` // none, basic, bearer
	AuthUser      string            `json:"authUser,omitempty"`
	AuthPass      string            `json:"authPass,omitempty"`
	AuthToken     string            `json:"authToken,omitempty"`
	AcceptedCodes string            `json:"acceptedCodes,omitempty"` // "200-299,301"
	Keyword       string            `json:"keyword,omitempty"`
	KeywordInvert bool              `json:"keywordInvert,omitempty"` // down when the keyword IS present
	JSONPath      string            `json:"jsonPath,omitempty"`      // data.items.0.status
	JSONExpected  string            `json:"jsonExpected,omitempty"`
	IgnoreTLS     bool              `json:"ignoreTls,omitempty"`
	NoRedirects   bool              `json:"noRedirects,omitempty"`
	// tcp, ping, ssl, dns, domain
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
	// dns
	RecordType string `json:"recordType,omitempty"` // A, AAAA, CNAME, MX, NS, TXT
	Resolver   string `json:"resolver,omitempty"`   // 1.1.1.1 or 1.1.1.1:53; empty = system
	Expected   string `json:"expected,omitempty"`   // must appear in an answer
	// ssl, domain: down when expiring within this many days
	ExpiryDays int `json:"expiryDays,omitempty"`
	// docker
	RequireHealthy bool `json:"requireHealthy,omitempty"`
}

// ParseConfig decodes and validates a monitor's settings.
func ParseConfig(typ string, raw json.RawMessage) (Config, error) {
	var c Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return c, fmt.Errorf("settings: %w", err)
		}
	}
	return c, c.Validate(typ)
}

// Validate checks the fields the type needs.
func (c Config) Validate(typ string) error {
	switch typ {
	case "http":
		u, err := url.Parse(c.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("enter a URL starting with http:// or https://")
		}
		if _, err := parseCodes(c.AcceptedCodes); err != nil {
			return err
		}
		switch c.Method {
		case "", "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
		default:
			return fmt.Errorf("unsupported method %q", c.Method)
		}
		switch c.AuthType {
		case "", "none", "basic", "bearer":
		default:
			return fmt.Errorf("unsupported auth %q", c.AuthType)
		}
	case "tcp":
		if c.Host == "" || c.Port < 1 || c.Port > 65535 {
			return errors.New("enter a host and a port between 1 and 65535")
		}
	case "ping":
		if c.Host == "" {
			return errors.New("enter a host name or IP address")
		}
	case "ssl":
		if c.Host == "" {
			return errors.New("enter a host name")
		}
		if c.Port < 0 || c.Port > 65535 {
			return errors.New("port must be between 1 and 65535")
		}
	case "dns":
		if c.Host == "" {
			return errors.New("enter the name to resolve")
		}
		switch strings.ToUpper(c.RecordType) {
		case "", "A", "AAAA", "CNAME", "MX", "NS", "TXT":
		default:
			return fmt.Errorf("unsupported record type %q", c.RecordType)
		}
		if c.Resolver != "" {
			host := c.Resolver
			if h, _, err := net.SplitHostPort(c.Resolver); err == nil {
				host = h
			}
			if net.ParseIP(host) == nil {
				return errors.New("resolver must be an IP address, optionally with :port")
			}
		}
	case "domain":
		if !strings.Contains(c.Host, ".") || strings.ContainsAny(c.Host, "/: ") {
			return errors.New("enter a domain name such as example.com")
		}
	case "push", "docker":
	default:
		return fmt.Errorf("unknown monitor type %q", typ)
	}
	if c.ExpiryDays < 0 || c.ExpiryDays > 365 {
		return errors.New("expiry warning must be between 0 and 365 days")
	}
	return nil
}

// Target is a short description of what is checked, for lists and messages.
func (c Config) Target(typ string) string {
	switch typ {
	case "http":
		return c.URL
	case "tcp":
		return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	case "ssl":
		if c.Port != 0 && c.Port != 443 {
			return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
		}
		return c.Host
	case "dns":
		rt := strings.ToUpper(c.RecordType)
		if rt == "" {
			rt = "A"
		}
		return c.Host + " " + rt
	case "ping", "domain":
		return c.Host
	}
	return ""
}

type codeRange struct{ lo, hi int }

func parseCodes(s string) ([]codeRange, error) {
	if strings.TrimSpace(s) == "" {
		return []codeRange{{200, 399}}, nil
	}
	var out []codeRange
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		lo, hi, isRange := strings.Cut(p, "-")
		a, err := strconv.Atoi(strings.TrimSpace(lo))
		b := a
		if err == nil && isRange {
			b, err = strconv.Atoi(strings.TrimSpace(hi))
		}
		if err != nil || a < 100 || b > 599 || a > b {
			return nil, fmt.Errorf("accepted status codes: %q is not a code or range like 200-299", p)
		}
		out = append(out, codeRange{a, b})
	}
	return out, nil
}

func codeOK(ranges []codeRange, code int) bool {
	for _, r := range ranges {
		if code >= r.lo && code <= r.hi {
			return true
		}
	}
	return false
}
