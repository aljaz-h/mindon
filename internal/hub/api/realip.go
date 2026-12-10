package api

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

// realIP sets r.RemoteAddr to the browser's address when the hub runs behind
// a reverse proxy, without letting clients choose it.
//
// Forwarded headers are believed only when the connection itself comes from
// a trusted proxy: by default any loopback or private address (a proxy on
// the same host or Docker network), else MINDON_TRUSTED_PROXIES.
// X-Forwarded-For is then read from the right: proxies append, so the
// leftmost entries are whatever the client sent. The first entry that is
// not itself a trusted proxy is the client. X-Real-IP and True-Client-IP are
// ignored because common proxy setups pass them through untouched.
//
// Login rate limits key on this address, so a spoofable value would make
// them useless (chi's middleware.RealIP trusts the leftmost entry from
// anyone).
func realIP(trusted proxyTrust) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ip := trusted.forwardedClient(r); ip != "" {
				r.RemoteAddr = net.JoinHostPort(ip, "0")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// proxyTrust says which peers may set X-Forwarded-For: nil nets means any
// loopback or private address (the default); none trusts nobody.
type proxyTrust struct {
	none bool
	nets []*net.IPNet
}

// parseProxyTrust reads MINDON_TRUSTED_PROXIES: empty or "private" for the
// default, "none", or a comma-separated list of CIDRs or addresses.
func parseProxyTrust(v string) (proxyTrust, error) {
	v = strings.TrimSpace(strings.ToLower(v))
	switch v {
	case "", "private":
		return proxyTrust{}, nil
	case "none":
		return proxyTrust{none: true}, nil
	}
	var t proxyTrust
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if ip := net.ParseIP(part); ip != nil && ip.To4() != nil {
				part += "/32"
			} else {
				part += "/128"
			}
		}
		_, n, err := net.ParseCIDR(part)
		if err != nil {
			return proxyTrust{}, fmt.Errorf("MINDON_TRUSTED_PROXIES: %q is not an address or CIDR", part)
		}
		t.nets = append(t.nets, n)
	}
	if len(t.nets) == 0 {
		return proxyTrust{none: true}, nil
	}
	return t, nil
}

func (t proxyTrust) trusts(ip net.IP) bool {
	if ip == nil || t.none {
		return false
	}
	if t.nets == nil {
		return privateHop(ip)
	}
	for _, n := range t.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// forwardedClient returns the client address from X-Forwarded-For when the
// peer is a trusted proxy, or "" to keep the peer address.
func (t proxyTrust) forwardedClient(r *http.Request) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if !t.trusts(net.ParseIP(peer)) {
		return ""
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for _, h := range strings.Split(v, ",") {
			if h = strings.TrimSpace(h); h != "" {
				hops = append(hops, h)
			}
		}
	}
	client := ""
	for i := len(hops) - 1; i >= 0; i-- {
		ip := net.ParseIP(hops[i])
		if ip == nil {
			break // garbage: stop at the last address we could trust
		}
		client = ip.String()
		if !t.trusts(ip) {
			break
		}
	}
	return client
}

func privateHop(ip net.IP) bool {
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}
