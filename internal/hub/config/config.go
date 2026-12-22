// Package config reads the hub's settings from flags and environment.
// Every setting has a default so the hub runs with no configuration at all.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Config is the hub configuration.
type Config struct {
	Addr         string
	DataDir      string
	PublicURL    string // used in install snippets; derived from the request when empty
	DockerSocket string
	LocalAgent   bool
	// DisableActions refuses container actions and shells on the hub's own
	// machine, whatever the per-server setting says.
	DisableActions bool
	LocalName      string
	// DiskHealth reads SMART data from the hub's own disks.
	DiskHealth bool
	Demo       bool
	LogLevel   string
	Retention  store.Retention
	Secret     []byte
	OIDC       OIDC
	// UpdateCheck asks GitHub once a day whether a newer release exists.
	UpdateCheck bool
	// ImageUpdates asks container registries for newer images on a schedule.
	ImageUpdates bool
	// MetricsPublic serves /metrics without an API key.
	MetricsPublic bool
	// SetupCode, if set, replaces the random code that guards creating the
	// first admin (for scripted installs and tests).
	SetupCode string
	// TrustedProxies lists who may set X-Forwarded-For: empty for any
	// private address, "none", or CIDRs.
	TrustedProxies string
}

// OIDC configures optional single sign-on. It is on when Issuer is set.
type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Name         string // button label
	// SignupRole lets unknown people in with this role; empty means only
	// existing accounts (matched by verified email) may use single sign-on.
	SignupRole string
	// DisablePassword hides the password form (admins can still use it at
	// /login?password=1 in an emergency).
	DisablePassword bool
}

// Enabled reports whether single sign-on is configured.
func (o OIDC) Enabled() bool { return o.Issuer != "" && o.ClientID != "" }

// Load parses flags (args without the program name) and MINDON_* variables.
// Flags win over environment variables.
func Load(args []string) (Config, error) {
	c := Config{
		Addr:           env("MINDON_ADDR", ":8090"),
		DataDir:        env("MINDON_DATA", "./data"),
		PublicURL:      strings.TrimRight(env("MINDON_PUBLIC_URL", ""), "/"),
		DockerSocket:   env("MINDON_DOCKER_SOCKET", "/var/run/docker.sock"),
		LocalName:      env("MINDON_LOCAL_NAME", ""),
		LogLevel:       env("MINDON_LOG_LEVEL", "info"),
		Demo:           envBool("MINDON_DEMO", false),
		DiskHealth:     envBool("MINDON_DISK_HEALTH", false),
		DisableActions: envBool("MINDON_DISABLE_ACTIONS", false),
		Retention:      store.DefaultRetention,
		UpdateCheck:    envBool("MINDON_UPDATE_CHECK", true),
		ImageUpdates:   envBool("MINDON_IMAGE_UPDATES", true),
		MetricsPublic:  envBool("MINDON_METRICS_PUBLIC", false),
		SetupCode:      env("MINDON_SETUP_CODE", ""),
		TrustedProxies: env("MINDON_TRUSTED_PROXIES", ""),
		OIDC: OIDC{
			Issuer:          strings.TrimRight(env("MINDON_OIDC_ISSUER", ""), "/"),
			ClientID:        env("MINDON_OIDC_CLIENT_ID", ""),
			ClientSecret:    env("MINDON_OIDC_CLIENT_SECRET", ""),
			Name:            env("MINDON_OIDC_NAME", "single sign-on"),
			SignupRole:      env("MINDON_OIDC_SIGNUP_ROLE", ""),
			DisablePassword: envBool("MINDON_OIDC_DISABLE_PASSWORD", false),
		},
	}
	localAgent := os.Getenv("MINDON_LOCAL_AGENT")
	fs := flag.NewFlagSet("mindon", flag.ContinueOnError)
	fs.StringVar(&c.Addr, "addr", c.Addr, "listen address")
	fs.StringVar(&c.DataDir, "data", c.DataDir, "data directory")
	fs.BoolVar(&c.Demo, "demo", c.Demo, "start with fake systems for UI development")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	// The demo has its own fake hosts; the real one would only add noise.
	c.LocalAgent = parseBool(localAgent, !c.Demo)

	var err error
	if c.Retention.Raw, err = envDur("MINDON_RETENTION_RAW", c.Retention.Raw); err != nil {
		return c, err
	}
	if c.Retention.Minute, err = envDur("MINDON_RETENTION_1M", c.Retention.Minute); err != nil {
		return c, err
	}
	if c.Retention.Hour, err = envDur("MINDON_RETENTION_1H", c.Retention.Hour); err != nil {
		return c, err
	}
	if r := c.OIDC.SignupRole; r != "" && !store.ValidRole(r) {
		return c, fmt.Errorf("MINDON_OIDC_SIGNUP_ROLE must be admin, editor or viewer, not %q", r)
	}
	if err := os.MkdirAll(c.DataDir, 0o750); err != nil {
		return c, fmt.Errorf("create data dir: %w", err)
	}
	c.Secret, err = loadSecret(c.DataDir)
	return c, err
}

// LogsDir holds the stored container logs, one file per day.
func (c Config) LogsDir() string { return filepath.Join(c.DataDir, "logs") }

// DBPath is the main database file.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, "mindon.db") }

// loadSecret returns MINDON_SECRET, or a key generated into secret.key on
// first run. It encrypts stored secrets in later phases.
func loadSecret(dir string) ([]byte, error) {
	if s := os.Getenv("MINDON_SECRET"); s != "" {
		return []byte(s), nil
	}
	path := filepath.Join(dir, "secret.key")
	b, err := os.ReadFile(path)
	if err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return []byte(strings.TrimSpace(string(b))), nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read secret: %w", err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	key := hex.EncodeToString(raw)
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write secret: %w", err)
	}
	return []byte(key), nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envBool(k string, def bool) bool { return parseBool(os.Getenv(k), def) }

func parseBool(v string, def bool) bool {
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

// envDur accepts Go durations plus a "d" suffix for days ("7d").
func envDur(k string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	if strings.HasSuffix(v, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(v, "d"))
		if err != nil {
			return 0, fmt.Errorf("%s: %w", k, err)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", k, err)
	}
	return d, nil
}
