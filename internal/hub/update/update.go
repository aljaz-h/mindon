// Package update asks GitHub, once a day, whether a newer Mindon release
// exists, and finds agent binaries and their checksums for self-update.
// Every failure is quiet: the hub works offline.
package update

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultURL is the GitHub API for the latest release.
const DefaultURL = "https://api.github.com/repos/aljaz-h/mindon/releases/latest"

// Release is what the hub knows about the newest release.
type Release struct {
	Version   string `json:"version"` // without the leading v
	URL       string `json:"url"`     // release notes
	Published int64  `json:"published"`
	assets    map[string]string
}

// Info is shown in the app.
type Info struct {
	Current   string   `json:"current"`
	Latest    *Release `json:"latest,omitempty"`
	Newer     bool     `json:"newer"`
	CheckedAt int64    `json:"checkedAt"`
	Enabled   bool     `json:"enabled"`
}

// Checker polls the release feed.
type Checker struct {
	URL     string
	Current string
	Enabled bool
	HTTP    *http.Client
	Log     *slog.Logger

	mu      sync.Mutex
	latest  *Release
	checked time.Time
}

// New returns a checker for this build.
func New(current string, enabled bool, log *slog.Logger) *Checker {
	return &Checker{URL: DefaultURL, Current: current, Enabled: enabled, HTTP: &http.Client{Timeout: 20 * time.Second}, Log: log}
}

// Run checks shortly after start and then daily.
func (c *Checker) Run(ctx context.Context) {
	if !c.Enabled {
		return
	}
	wait := 30 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := c.Check(ctx); err != nil {
			c.Log.Debug("update check", "err", err)
			wait = 6 * time.Hour
		} else {
			wait = 24 * time.Hour
		}
	}
}

// Check fetches the latest release now.
func (c *Checker) Check(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mindon-hub/"+c.Current)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("release feed answered %s", resp.Status)
	}
	var gh struct {
		Tag       string    `json:"tag_name"`
		HTMLURL   string    `json:"html_url"`
		Draft     bool      `json:"draft"`
		Pre       bool      `json:"prerelease"`
		Published time.Time `json:"published_at"`
		Assets    []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&gh); err != nil {
		return fmt.Errorf("release feed: %w", err)
	}
	if gh.Tag == "" || gh.Draft {
		return errors.New("release feed has no release")
	}
	r := &Release{Version: strings.TrimPrefix(gh.Tag, "v"), URL: gh.HTMLURL, Published: gh.Published.UnixMilli(), assets: map[string]string{}}
	for _, a := range gh.Assets {
		r.assets[a.Name] = a.URL
	}
	c.mu.Lock()
	c.latest, c.checked = r, time.Now()
	c.mu.Unlock()
	return nil
}

// Info reports what is known.
func (c *Checker) Info() Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	in := Info{Current: c.Current, Latest: c.latest, Enabled: c.Enabled}
	if !c.checked.IsZero() {
		in.CheckedAt = c.checked.UnixMilli()
	}
	if c.latest != nil {
		in.Newer = Newer(c.latest.Version, c.Current)
	}
	return in
}

// Newer reports whether version a is newer than b. Versions are
// MAJOR.MINOR.PATCH with an optional -suffix; a suffixed version (0.5.0-dev)
// sorts before the plain one (0.5.0). Build metadata after "+" (the edge
// image's 0.5.1+edge.abc1234) is ignored, as in semver.
func Newer(a, b string) bool {
	pa, sa := parse(a)
	pb, sb := parse(b)
	for i := range 3 {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return sa == "" && sb != ""
}

func parse(v string) ([3]int, string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, " ") // "0.5.0 · built-in"
	v, _, _ = strings.Cut(v, "+") // "0.5.1+edge.abc1234"
	core, suffix, _ := strings.Cut(v, "-")
	var out [3]int
	for i, p := range strings.SplitN(core, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out, suffix
}

// AgentBinary is a release asset the agent can install.
type AgentBinary struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
}

// ErrNoRelease means no release is known yet (offline, or checks off).
var ErrNoRelease = errors.New("no release information yet: the hub needs internet access to GitHub")

// Agent finds the agent binary for an architecture (amd64, arm64, armv7) in
// the latest release, with its checksum from SHA256SUMS.
func (c *Checker) Agent(ctx context.Context, arch string) (AgentBinary, error) {
	c.mu.Lock()
	r := c.latest
	c.mu.Unlock()
	if r == nil {
		if err := c.Check(ctx); err != nil {
			return AgentBinary{}, ErrNoRelease
		}
		c.mu.Lock()
		r = c.latest
		c.mu.Unlock()
	}
	name := "mindon-agent_linux_" + arch
	url, ok := r.assets[name]
	if !ok {
		return AgentBinary{}, fmt.Errorf("release %s has no %s", r.Version, name)
	}
	sums, ok := r.assets["SHA256SUMS"]
	if !ok {
		return AgentBinary{}, fmt.Errorf("release %s has no SHA256SUMS", r.Version)
	}
	sum, err := c.checksum(ctx, sums, name)
	if err != nil {
		return AgentBinary{}, err
	}
	return AgentBinary{Version: r.Version, URL: url, SHA256: sum}, nil
}

func (c *Checker) checksum(ctx context.Context, url, name string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("SHA256SUMS answered %s", resp.Status)
	}
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("SHA256SUMS has no line for %s", name)
}
