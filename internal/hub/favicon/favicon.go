// Package favicon finds and downloads a web app's icon, for start page
// tiles. Self-hosted apps usually serve one even on a LAN without internet,
// so this keeps icons offline-friendly without bundling brand logos.
package favicon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/netguard"
)

// MaxIcon is the largest icon accepted, fetched or uploaded.
const MaxIcon = 256 << 10

// Icon is an image ready to store.
type Icon struct {
	ID   string // sha256 of Data, hex
	Mime string
	Data []byte
}

// ErrNotImage means the bytes aren't a picture we serve.
var ErrNotImage = errors.New("not a PNG, JPEG, GIF, WebP, ICO or SVG image")

// Check validates image bytes and works out their type. SVGs are accepted
// because they are only ever shown through <img> and served with a CSP that
// forbids scripts, so they can't run code.
func Check(data []byte) (Icon, error) {
	if len(data) == 0 {
		return Icon{}, ErrNotImage
	}
	if len(data) > MaxIcon {
		return Icon{}, fmt.Errorf("image is larger than %d KB", MaxIcon>>10)
	}
	mime := http.DetectContentType(data)
	switch {
	case mime == "image/png", mime == "image/jpeg", mime == "image/gif", mime == "image/webp", mime == "image/x-icon", mime == "image/vnd.microsoft.icon":
		if mime == "image/vnd.microsoft.icon" {
			mime = "image/x-icon"
		}
	case isSVG(data):
		mime = "image/svg+xml"
	default:
		return Icon{}, ErrNotImage
	}
	sum := sha256.Sum256(data)
	return Icon{ID: hex.EncodeToString(sum[:]), Mime: mime, Data: data}, nil
}

func isSVG(data []byte) bool {
	head := bytes.ToLower(data[:min(len(data), 1024)])
	head = bytes.TrimLeft(head, "\ufeff \t\r\n")
	if !(bytes.HasPrefix(head, []byte("<svg")) || bytes.HasPrefix(head, []byte("<?xml")) || bytes.HasPrefix(head, []byte("<!--"))) {
		return false
	}
	return bytes.Contains(head, []byte("<svg"))
}

// Fetcher downloads icons.
type Fetcher struct {
	HTTP *http.Client
}

// New returns a fetcher that never dials cloud metadata. It accepts
// self-signed certificates: homelab apps often use them, and an icon is
// only a picture (checked by Check and served without scripts).
func New() *Fetcher {
	tr := &http.Transport{
		DialContext:         netguard.Dialer().DialContext,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // icons only; see comment
		TLSHandshakeTimeout: 5 * time.Second,
		Proxy:               http.ProxyFromEnvironment,
	}
	return &Fetcher{HTTP: &http.Client{Transport: tr, Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("redirect to a non-web address")
			}
			return nil
		}}}
}

// Fetch finds the best icon of the web app at pageURL: the largest icon
// its page declares, else /favicon.ico.
func (f *Fetcher) Fetch(ctx context.Context, pageURL string) (Icon, error) {
	base, err := url.Parse(pageURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return Icon{}, errors.New("enter the app's web address, like http://192.168.1.10:8096")
	}
	var candidates []string
	if page, err := f.get(ctx, base.String(), 512<<10); err == nil {
		candidates = iconLinks(page, base)
	}
	root := &url.URL{Scheme: base.Scheme, Host: base.Host}
	for _, p := range []string{"/apple-touch-icon.png", "/favicon.ico", "/favicon.svg", "/favicon.png"} {
		candidates = append(candidates, root.JoinPath(p).String())
	}
	var lastErr error = errors.New("no icon found")
	seen := map[string]bool{}
	for _, c := range candidates {
		if seen[c] {
			continue
		}
		seen[c] = true
		data, err := f.get(ctx, c, MaxIcon+1)
		if err != nil {
			lastErr = err
			continue
		}
		ic, err := Check(data)
		if err != nil {
			lastErr = err
			continue
		}
		return ic, nil
	}
	return Icon{}, fmt.Errorf("no icon found at %s: %w", base.Host, lastErr)
}

func (f *Fetcher) get(ctx context.Context, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mindon (start page icon)")
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

var (
	linkTag = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	attr    = regexp.MustCompile(`(?is)\b(rel|href|sizes|type)\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
)

// iconLinks returns the page's declared icons, biggest first; apple touch
// icons count as 180 px when they don't say.
func iconLinks(page []byte, base *url.URL) []string {
	type link struct {
		href string
		size int
	}
	var links []link
	for _, tag := range linkTag.FindAll(page, 50) {
		a := map[string]string{}
		for _, m := range attr.FindAllSubmatch(tag, -1) {
			a[strings.ToLower(string(m[1]))] = strings.Trim(string(m[2]), `"'`)
		}
		rel := strings.ToLower(a["rel"])
		if !strings.Contains(rel, "icon") || strings.Contains(rel, "mask-icon") || a["href"] == "" {
			continue
		}
		ref, err := url.Parse(strings.TrimSpace(a["href"]))
		if err != nil {
			continue
		}
		abs := base.ResolveReference(ref)
		if abs.Scheme != "http" && abs.Scheme != "https" {
			continue
		}
		size := 16
		if strings.Contains(rel, "apple-touch") {
			size = 180
		}
		if s := strings.ToLower(a["sizes"]); s == "any" || strings.Contains(a["type"], "svg") || strings.HasSuffix(strings.ToLower(abs.Path), ".svg") {
			size = 512
		} else if w, _, ok := strings.Cut(s, "x"); ok {
			if n, err := strconv.Atoi(w); err == nil {
				size = n
			}
		}
		links = append(links, link{abs.String(), size})
	}
	sort.SliceStable(links, func(i, j int) bool { return links[i].size > links[j].size })
	out := make([]string, len(links))
	for i, l := range links {
		out[i] = l.href
	}
	return out
}
