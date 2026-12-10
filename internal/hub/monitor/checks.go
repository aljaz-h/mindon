package monitor

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/aljaz-h/mindon/internal/hub/netguard"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// Result is the outcome of one check.
type Result struct {
	OK        bool
	LatencyMS *float64
	Msg       string
	// CertExpires is the TLS certificate's expiry (unix ms), when known.
	CertExpires int64
}

func fail(format string, a ...any) Result { return Result{Msg: fmt.Sprintf(format, a...)} }

func ms(d time.Duration) *float64 {
	v := float64(d.Microseconds()) / 1000
	return &v
}

// ContainerLookup reports a container's state for docker monitors: found is
// false when the container doesn't exist, online false when its server's
// agent is not connected.
type ContainerLookup func(systemID, name string) (state, health string, found, online bool)

// Checker runs checks. It caches slow-changing answers (domain expiry).
type Checker struct {
	Containers ContainerLookup
	// RDAPBase is the RDAP service for domain expiry (default rdap.org).
	RDAPBase string
	// Fake, when set, answers checks it recognises instead of the network
	// (demo mode).
	Fake func(Spec) (Result, bool)
	mu   sync.Mutex
	rdap map[string]rdapEntry
}

type rdapEntry struct {
	expires time.Time
	fetched time.Time
}

// Spec is everything a check needs.
type Spec struct {
	Type          string
	Config        Config
	Timeout       time.Duration
	SystemID      string
	ContainerName string
}

// Check runs one check. Push monitors are not checked here (see Engine).
func (c *Checker) Check(ctx context.Context, s Spec) Result {
	if c.Fake != nil {
		if r, ok := c.Fake(s); ok {
			return r
		}
	}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	switch s.Type {
	case "http":
		return checkHTTP(ctx, s.Config, s.Timeout)
	case "tcp":
		return checkTCP(ctx, s.Config)
	case "ping":
		return checkPing(ctx, s.Config)
	case "dns":
		return checkDNS(ctx, s.Config)
	case "ssl":
		return checkSSL(ctx, s.Config)
	case "domain":
		return c.checkDomain(ctx, s.Config)
	case "docker":
		return c.checkDocker(s)
	}
	return fail("unknown monitor type %q", s.Type)
}

func checkHTTP(ctx context.Context, c Config, timeout time.Duration) Result {
	codes, _ := parseCodes(c.AcceptedCodes)
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         netguard.Dialer().DialContext,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: c.IgnoreTLS}, //nolint:gosec // user's choice per monitor
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: timeout,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}
	if c.NoRedirects {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	} else {
		client.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("more than 10 redirects")
			}
			return nil
		}
	}
	method := c.Method
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if c.Body != "" {
		body = strings.NewReader(c.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL, body)
	if err != nil {
		return fail("%v", err)
	}
	req.Header.Set("User-Agent", "Mindon-Uptime/1")
	req.Header.Set("Accept", "*/*")
	if c.Body != "" && strings.HasPrefix(strings.TrimSpace(c.Body), "{") {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	switch c.AuthType {
	case "basic":
		req.SetBasicAuth(c.AuthUser, c.AuthPass)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+c.AuthToken)
	}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return fail("%s", describeHTTPErr(err))
	}
	defer res.Body.Close()
	needBody := c.Keyword != "" || c.JSONPath != ""
	var data []byte
	if needBody {
		data, err = io.ReadAll(io.LimitReader(res.Body, 2<<20))
		if err != nil {
			return fail("reading body: %v", err)
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	}
	r := Result{LatencyMS: ms(time.Since(start))}
	if res.TLS != nil && len(res.TLS.PeerCertificates) > 0 {
		r.CertExpires = res.TLS.PeerCertificates[0].NotAfter.UnixMilli()
	}
	status := fmt.Sprintf("HTTP %d", res.StatusCode)
	if !codeOK(codes, res.StatusCode) {
		r.Msg = status + " " + http.StatusText(res.StatusCode)
		return r
	}
	if c.Keyword != "" {
		found := bytes.Contains(data, []byte(c.Keyword))
		if found == c.KeywordInvert {
			if c.KeywordInvert {
				r.Msg = fmt.Sprintf("%s, but found %q", status, c.Keyword)
			} else {
				r.Msg = fmt.Sprintf("%s, but %q is missing", status, c.Keyword)
			}
			return r
		}
	}
	if c.JSONPath != "" {
		got, err := jsonQuery(data, c.JSONPath)
		if err != nil {
			r.Msg = fmt.Sprintf("%s, %v", status, err)
			return r
		}
		if c.JSONExpected != "" && got != c.JSONExpected {
			r.Msg = fmt.Sprintf("%s, %s is %q, expected %q", status, c.JSONPath, got, c.JSONExpected)
			return r
		}
	}
	r.OK = true
	r.Msg = status
	return r
}

func describeHTTPErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
		return "timed out"
	case errors.As(err, &dnsErr):
		return "DNS: " + dnsErr.Err + " (" + dnsErr.Name + ")"
	}
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return "TLS certificate: " + certErr.Err.Error()
	}
	return err.Error()
}

// jsonQuery follows a dotted path ("data.items.0.status", "$.a[0].b") and
// returns the value as text.
func jsonQuery(data []byte, path string) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", errors.New("response is not JSON")
	}
	p := strings.TrimPrefix(strings.TrimPrefix(path, "$"), ".")
	p = strings.NewReplacer("[", ".", "]", "").Replace(p)
	for _, key := range strings.Split(p, ".") {
		if key == "" {
			continue
		}
		switch cur := v.(type) {
		case map[string]any:
			next, ok := cur[key]
			if !ok {
				return "", fmt.Errorf("%s not found", path)
			}
			v = next
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(cur) {
				return "", fmt.Errorf("%s not found", path)
			}
			v = cur[i]
		default:
			return "", fmt.Errorf("%s not found", path)
		}
	}
	switch t := v.(type) {
	case string:
		return t, nil
	case nil:
		return "null", nil
	case map[string]any, []any:
		b, _ := json.Marshal(t)
		return string(b), nil
	default:
		return fmt.Sprint(t), nil
	}
}

func checkTCP(ctx context.Context, c Config) Result {
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	start := time.Now()
	conn, err := netguard.Dialer().DialContext(ctx, "tcp", addr)
	if err != nil {
		return fail("%s", describeNetErr(err))
	}
	conn.Close()
	return Result{OK: true, LatencyMS: ms(time.Since(start)), Msg: "port open"}
}

func describeNetErr(err error) string {
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
		return "timed out"
	case errors.As(err, &dnsErr):
		return "DNS: " + dnsErr.Err + " (" + dnsErr.Name + ")"
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return op.Err.Error()
	}
	return err.Error()
}

func checkSSL(ctx context.Context, c Config) Result {
	port := c.Port
	if port == 0 {
		port = 443
	}
	start := time.Now()
	d := &tls.Dialer{NetDialer: netguard.Dialer(), Config: &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(c.Host, strconv.Itoa(port)))
	if err != nil {
		var certErr *tls.CertificateVerificationError
		if errors.As(err, &certErr) {
			return fail("TLS certificate: %v", certErr.Err)
		}
		return fail("%s", describeNetErr(err))
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return fail("no certificate")
	}
	return expiryResult(certs[0].NotAfter, c.ExpiryDays, "certificate", ms(time.Since(start)))
}

func expiryResult(exp time.Time, warnDays int, what string, lat *float64) Result {
	if warnDays == 0 {
		warnDays = 14
	}
	left := time.Until(exp)
	days := int(left.Hours() / 24)
	r := Result{LatencyMS: lat, CertExpires: exp.UnixMilli()}
	switch {
	case left <= 0:
		r.Msg = fmt.Sprintf("%s expired on %s", what, exp.Format("2 Jan 2006"))
	case days < warnDays:
		r.Msg = fmt.Sprintf("%s expires in %d day%s (%s)", what, days, plural(days), exp.Format("2 Jan 2006"))
	default:
		r.OK = true
		r.Msg = fmt.Sprintf("%s valid for %d days", what, days)
	}
	return r
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func checkDNS(ctx context.Context, c Config) Result {
	res := net.DefaultResolver
	if c.Resolver != "" {
		server := c.Resolver
		if _, _, err := net.SplitHostPort(server); err != nil {
			server = net.JoinHostPort(server, "53")
		}
		res = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server)
		}}
	}
	start := time.Now()
	var answers []string
	var err error
	switch strings.ToUpper(c.RecordType) {
	case "", "A", "AAAA":
		network := "ip4"
		if strings.EqualFold(c.RecordType, "AAAA") {
			network = "ip6"
		}
		var ips []net.IP
		ips, err = res.LookupIP(ctx, network, c.Host)
		for _, ip := range ips {
			answers = append(answers, ip.String())
		}
	case "CNAME":
		var cn string
		cn, err = res.LookupCNAME(ctx, c.Host)
		answers = append(answers, cn)
	case "MX":
		var mx []*net.MX
		mx, err = res.LookupMX(ctx, c.Host)
		for _, m := range mx {
			answers = append(answers, m.Host)
		}
	case "NS":
		var ns []*net.NS
		ns, err = res.LookupNS(ctx, c.Host)
		for _, n := range ns {
			answers = append(answers, n.Host)
		}
	case "TXT":
		answers, err = res.LookupTXT(ctx, c.Host)
	}
	lat := ms(time.Since(start))
	if err != nil {
		return Result{LatencyMS: lat, Msg: describeNetErr(err)}
	}
	if len(answers) == 0 {
		return Result{LatencyMS: lat, Msg: "no records"}
	}
	summary := strings.Join(answers, ", ")
	if len(summary) > 200 {
		summary = summary[:200] + "…"
	}
	if c.Expected != "" {
		for _, a := range answers {
			if strings.Contains(strings.ToLower(a), strings.ToLower(c.Expected)) {
				return Result{OK: true, LatencyMS: lat, Msg: summary}
			}
		}
		return Result{LatencyMS: lat, Msg: fmt.Sprintf("%q not in answer: %s", c.Expected, summary)}
	}
	return Result{OK: true, LatencyMS: lat, Msg: summary}
}

func checkPing(ctx context.Context, c Config) Result {
	ipAddr, err := net.DefaultResolver.LookupIPAddr(ctx, c.Host)
	if err != nil || len(ipAddr) == 0 {
		return fail("DNS: cannot resolve %s", c.Host)
	}
	ip := ipAddr[0].IP
	v4 := ip.To4() != nil
	// Unprivileged ICMP ("udp") works where ping_group_range allows it;
	// raw sockets need root or CAP_NET_RAW (the hub image runs as root).
	var conn *icmp.PacketConn
	var dst net.Addr
	for _, network := range pingNetworks(v4) {
		conn, err = icmp.ListenPacket(network, "")
		if err == nil {
			if strings.HasPrefix(network, "udp") {
				dst = &net.UDPAddr{IP: ip}
			} else {
				dst = &net.IPAddr{IP: ip}
			}
			break
		}
	}
	if conn == nil {
		return fail("ping not permitted here (%v); run the hub as root or allow unprivileged ping", err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	var typ icmp.Type = ipv4.ICMPTypeEcho
	proto := 1
	if !v4 {
		typ, proto = ipv6.ICMPTypeEchoRequest, 58
	}
	id := os.Getpid() & 0xffff
	seq := int(time.Now().UnixNano() & 0x7fff)
	msg := icmp.Message{Type: typ, Body: &icmp.Echo{ID: id, Seq: seq, Data: []byte("mindon")}}
	b, err := msg.Marshal(nil)
	if err != nil {
		return fail("%v", err)
	}
	start := time.Now()
	if _, err := conn.WriteTo(b, dst); err != nil {
		return fail("%s", describeNetErr(err))
	}
	buf := make([]byte, 1500)
	for {
		n, peer, err := conn.ReadFrom(buf)
		if err != nil {
			return fail("no reply (%s)", describeNetErr(err))
		}
		rm, err := icmp.ParseMessage(proto, buf[:n])
		if err != nil {
			continue
		}
		echo, ok := rm.Body.(*icmp.Echo)
		if !ok || echo.Seq != seq || !sameIP(peer, ip) {
			continue
		}
		if rm.Type == ipv4.ICMPTypeEchoReply || rm.Type == ipv6.ICMPTypeEchoReply {
			return Result{OK: true, LatencyMS: ms(time.Since(start)), Msg: "reply from " + ip.String()}
		}
	}
}

func pingNetworks(v4 bool) []string {
	if v4 {
		return []string{"udp4", "ip4:icmp"}
	}
	return []string{"udp6", "ip6:ipv6-icmp"}
}

func sameIP(a net.Addr, ip net.IP) bool {
	switch t := a.(type) {
	case *net.UDPAddr:
		return t.IP.Equal(ip)
	case *net.IPAddr:
		return t.IP.Equal(ip)
	}
	return false
}

func (c *Checker) checkDocker(s Spec) Result {
	if s.SystemID == "" || s.ContainerName == "" {
		return fail("pick a server and a container")
	}
	if c.Containers == nil {
		return fail("container state unavailable")
	}
	state, health, found, online := c.Containers(s.SystemID, s.ContainerName)
	switch {
	case !online:
		return fail("the server's agent is offline")
	case !found:
		return fail("container %s not found", s.ContainerName)
	case state != "running":
		return fail("container is %s", state)
	case s.Config.RequireHealthy && health != "" && health != "healthy":
		return fail("container is running but %s", health)
	}
	if health != "" {
		return Result{OK: true, Msg: "running, " + health}
	}
	return Result{OK: true, Msg: "running"}
}

// checkDomain asks RDAP for the registration expiry, at most every 12 hours.
func (c *Checker) checkDomain(ctx context.Context, cfg Config) Result {
	domain := strings.ToLower(strings.TrimSuffix(cfg.Host, "."))
	c.mu.Lock()
	if c.rdap == nil {
		c.rdap = map[string]rdapEntry{}
	}
	e, ok := c.rdap[domain]
	c.mu.Unlock()
	if !ok || time.Since(e.fetched) > 12*time.Hour {
		exp, err := c.fetchRDAP(ctx, domain)
		if err != nil {
			if ok { // keep the last known answer through RDAP hiccups
				return expiryResult(e.expires, cfg.ExpiryDays, "domain", nil)
			}
			return fail("RDAP lookup failed: %v", err)
		}
		e = rdapEntry{expires: exp, fetched: time.Now()}
		c.mu.Lock()
		c.rdap[domain] = e
		c.mu.Unlock()
	}
	r := expiryResult(e.expires, cfg.ExpiryDays, "domain", nil)
	r.CertExpires = 0 // not a certificate
	return r
}

func (c *Checker) fetchRDAP(ctx context.Context, domain string) (time.Time, error) {
	base := c.RDAPBase
	if base == "" {
		base = "https://rdap.org"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/domain/"+url.PathEscape(domain), nil)
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return time.Time{}, errors.New(describeHTTPErr(err))
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return time.Time{}, errors.New("domain not found (or its registry has no RDAP service)")
	}
	if res.StatusCode != http.StatusOK {
		return time.Time{}, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	var body struct {
		Events []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body); err != nil {
		return time.Time{}, fmt.Errorf("bad RDAP answer: %w", err)
	}
	for _, ev := range body.Events {
		if ev.Action == "expiration" {
			t, err := time.Parse(time.RFC3339, ev.Date)
			if err != nil {
				return time.Time{}, fmt.Errorf("bad expiry date %q", ev.Date)
			}
			return t, nil
		}
	}
	return time.Time{}, errors.New("registry does not publish an expiry date")
}
