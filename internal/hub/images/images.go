// Package images finds containers whose image has a newer build in its
// registry: it asks each registry for the current digest of every tag in
// use (once per tag, whatever the number of containers), compares it with
// the digests the agents report, and announces each new digest once.
package images

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/registry"
	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// IgnoreLabel set to "false" on a container skips update checks for it.
const IgnoreLabel = "mindon.updates"

// Settings are stored in kv "updates".
type Settings struct {
	Enabled    bool `json:"enabled"`
	EveryHours int  `json:"everyHours"`
	Notify     bool `json:"notify"`
	// Channels to notify; empty means the default channels.
	Channels []int64 `json:"channels"`
}

// DefaultSettings: check every 6 hours and notify the default channels.
var DefaultSettings = Settings{Enabled: true, EveryHours: 6, Notify: true, Channels: []int64{}}

const kvKey = "updates"

// Lookup asks registries about tags. *registry.Client implements it; the
// demo and tests use fakes.
type Lookup interface {
	Digest(ctx context.Context, r registry.Ref) (string, error)
	Version(ctx context.Context, r registry.Ref, digest, arch string) (string, error)
}

// Dispatcher sends notifications.
type Dispatcher interface {
	Dispatch(ctx context.Context, channelIDs []int64, monitorID int64, m notify.Message)
	DefaultChannels(ctx context.Context) []int64
}

// Service runs the checks.
type Service struct {
	st     *store.Store
	box    *secretbox.Box
	live   *live.Broker
	notify Dispatcher
	log    *slog.Logger
	// Lookup defaults to a registry client using the saved credentials.
	Lookup Lookup
	// BaseURL gives links in notifications.
	BaseURL func() string
	// PerRegistry and Parallel bound concurrent requests.
	PerRegistry, Parallel int
	// Disabled turns scheduled checks off (demo mode keeps them on with a
	// fake Lookup).
	Disabled bool

	mu      sync.Mutex
	running bool
	lastRun time.Time
	trigger chan struct{}
}

// New creates the service. notifier may be nil.
func New(st *store.Store, box *secretbox.Box, broker *live.Broker, notifier Dispatcher, log *slog.Logger) *Service {
	s := &Service{st: st, box: box, live: broker, notify: notifier, log: log, PerRegistry: 2, Parallel: 6, trigger: make(chan struct{}, 1)}
	c := registry.New(s.credentials)
	c.Insecure = s.insecure
	s.Lookup = c
	return s
}

// Settings returns the saved settings or the defaults.
func (s *Service) Settings(ctx context.Context) Settings {
	set := DefaultSettings
	if raw, err := s.st.GetKV(ctx, kvKey); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &set)
	}
	if set.EveryHours < 1 {
		set.EveryHours = DefaultSettings.EveryHours
	}
	if set.Channels == nil {
		set.Channels = []int64{}
	}
	return set
}

// SaveSettings validates and stores settings.
func (s *Service) SaveSettings(ctx context.Context, set Settings) (Settings, error) {
	if set.EveryHours < 1 || set.EveryHours > 24*7 {
		return set, errors.New("check every 1 to 168 hours")
	}
	if set.Channels == nil {
		set.Channels = []int64{}
	}
	b, _ := json.Marshal(set)
	return set, s.st.SetKV(ctx, kvKey, string(b))
}

// SealSecret encrypts a registry password or token for storage.
func (s *Service) SealSecret(secret string) (string, error) {
	if secret == "" {
		return "", nil
	}
	return s.box.Seal([]byte(secret))
}

func (s *Service) credentials(host string) (string, string) {
	r, err := s.st.RegistryByHost(context.Background(), host)
	if err != nil || r.Secret == "" {
		return r.Username, ""
	}
	pass, err := s.box.Open(r.Secret)
	if err != nil {
		s.log.Warn("registry credentials can't be decrypted: was MINDON_SECRET changed?", "host", host)
		return r.Username, ""
	}
	return r.Username, string(pass)
}

func (s *Service) insecure(host string) bool {
	r, err := s.st.RegistryByHost(context.Background(), host)
	return err == nil && r.Insecure
}

// Run checks on the configured schedule until ctx ends. The schedule
// continues from the last stored check, so restarting the hub doesn't
// re-check everything; a check is never sooner than two minutes after
// start, so agents have reported their containers first.
func (s *Service) Run(ctx context.Context) {
	if checks, err := s.st.ImageChecks(ctx); err == nil {
		s.mu.Lock()
		for _, c := range checks {
			if t := time.UnixMilli(c.CheckedAt); t.After(s.lastRun) {
				s.lastRun = t
			}
		}
		s.mu.Unlock()
	}
	start := time.Now()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.trigger:
			s.CheckAll(ctx)
			continue
		}
		set := s.Settings(ctx)
		s.mu.Lock()
		due := time.Since(s.lastRun) >= time.Duration(set.EveryHours)*time.Hour
		s.mu.Unlock()
		if set.Enabled && !s.Disabled && due && time.Since(start) >= 2*time.Minute {
			s.CheckAll(ctx)
		}
	}
}

// CheckNow starts a check in the background unless one is running. It
// reports whether a new check was started.
func (s *Service) CheckNow() bool {
	s.mu.Lock()
	busy := s.running
	s.mu.Unlock()
	if busy {
		return false
	}
	select {
	case s.trigger <- struct{}{}:
		return true
	default:
		return false
	}
}

// Running reports whether a check is in progress, and when the last ended.
func (s *Service) Running() (bool, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running, s.lastRun
}

// target is one image reference and the containers using it.
type target struct {
	ref        registry.Ref
	containers []store.Container
}

// CheckAll asks the registry about every image reference in use, then
// announces new updates. It returns the number of references checked.
func (s *Service) CheckAll(ctx context.Context) int {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return 0
	}
	s.running = true
	s.mu.Unlock()
	s.publish()
	defer func() {
		s.mu.Lock()
		s.running, s.lastRun = false, time.Now()
		s.mu.Unlock()
		s.publish()
	}()

	containers, err := s.st.Containers(ctx, "")
	if err != nil {
		s.log.Warn("update check", "err", err)
		return 0
	}
	targets := map[string]*target{}
	for _, c := range containers {
		ref, ok := checkable(c)
		if !ok {
			continue
		}
		k := ref.String()
		if targets[k] == nil {
			targets[k] = &target{ref: ref}
		}
		targets[k].containers = append(targets[k].containers, c)
	}
	keep := map[string]bool{}
	for k := range targets {
		keep[k] = true
	}
	if err := s.st.PruneImageChecks(ctx, keep); err != nil {
		s.log.Warn("prune image checks", "err", err)
	}
	s.checkTargets(ctx, targets)
	s.announce(ctx)
	return len(targets)
}

// checkable returns the reference to check for a container, if any.
func checkable(c store.Container) (registry.Ref, bool) {
	if c.ImageRef == "" || c.ImageID == "" || len(c.RepoDigests) == 0 || strings.EqualFold(c.Labels[IgnoreLabel], "false") {
		return registry.Ref{}, false
	}
	ref, err := registry.ParseRef(c.ImageRef)
	if err != nil || ref.Digest != "" {
		return registry.Ref{}, false
	}
	return ref, true
}

// checkTargets runs the digest lookups, a few at a time per registry.
func (s *Service) checkTargets(ctx context.Context, targets map[string]*target) {
	perReg := map[string]chan struct{}{}
	all := make(chan struct{}, max(1, s.Parallel))
	var wg sync.WaitGroup
	for _, t := range targets {
		sem := perReg[t.ref.Registry]
		if sem == nil {
			sem = make(chan struct{}, max(1, s.PerRegistry))
			perReg[t.ref.Registry] = sem
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			all <- struct{}{}
			defer func() { <-all; <-sem }()
			s.checkOne(ctx, t)
		}()
	}
	wg.Wait()
}

func (s *Service) checkOne(ctx context.Context, t *target) {
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res := store.ImageCheck{Ref: t.ref.String(), CheckedAt: time.Now().UnixMilli()}
	digest, err := s.Lookup.Digest(cctx, t.ref)
	if err != nil {
		res.Error = err.Error()
		s.log.Info("image check failed", "image", t.ref.Short(), "err", err)
	} else {
		res.Digest = digest
	}
	if err := s.st.SaveImageCheck(ctx, res); err != nil {
		s.log.Warn("save image check", "err", err)
	}
}

// Status is one container's update state.
type Status struct {
	ContainerID   int64  `json:"containerId"`
	SystemID      string `json:"systemId"`
	Name          string `json:"name"`
	State         string `json:"state"` // running, exited, …
	Image         string `json:"image"` // nginx:1.27
	Ref           string `json:"ref,omitempty"`
	Status        string `json:"status"` // update, current, local, pinned, ignored, unchecked, error, unknown
	LocalDigest   string `json:"localDigest,omitempty"`
	RemoteDigest  string `json:"remoteDigest,omitempty"`
	LocalVersion  string `json:"localVersion,omitempty"`
	RemoteVersion string `json:"remoteVersion,omitempty"`
	CheckedAt     int64  `json:"checkedAt,omitempty"`
	// PublishedAt is when Mindon first saw the registry's current digest.
	PublishedAt int64  `json:"publishedAt,omitempty"`
	Error       string `json:"error,omitempty"`
}

// Update statuses.
const (
	StatusUpdate    = "update"
	StatusCurrent   = "current"
	StatusLocal     = "local"     // built here, not from a registry
	StatusPinned    = "pinned"    // reference names a digest
	StatusIgnored   = "ignored"   // mindon.updates=false
	StatusUnchecked = "unchecked" // not asked yet
	StatusError     = "error"
	StatusUnknown   = "unknown" // agent too old to report image details
)

// StatusOf works out one container's status from the stored checks.
func StatusOf(c store.Container, checks map[string]store.ImageCheck) Status {
	st := Status{ContainerID: c.ID, SystemID: c.SystemID, Name: c.Name, State: c.State, Image: c.ImageRef, LocalVersion: c.ImageVersion}
	if st.Image == "" {
		st.Image = c.Image
	}
	ref, err := registry.ParseRef(c.ImageRef)
	switch {
	case c.ImageRef == "" || c.ImageID == "":
		st.Status = StatusUnknown
		return st
	case err != nil:
		st.Status = StatusLocal
		return st
	case ref.Digest != "":
		st.Status = StatusPinned
		return st
	case strings.EqualFold(c.Labels[IgnoreLabel], "false"):
		st.Status = StatusIgnored
		return st
	case len(c.RepoDigests) == 0:
		st.Status = StatusLocal
		return st
	}
	st.Image, st.Ref = ref.Short(), ref.String()
	st.LocalDigest = registry.LocalDigest(c.RepoDigests, ref)
	chk, ok := checks[ref.String()]
	if !ok {
		st.Status = StatusUnchecked
		return st
	}
	st.CheckedAt, st.Error = chk.CheckedAt, chk.Error
	if chk.Digest == "" {
		st.Status = StatusError
		return st
	}
	st.RemoteDigest, st.PublishedAt = chk.Digest, chk.ChangedAt
	if registry.HasDigest(c.RepoDigests, ref, chk.Digest) {
		st.Status = StatusCurrent
		st.RemoteVersion = c.ImageVersion
		return st
	}
	st.Status = StatusUpdate
	if chk.VersionDigest == chk.Digest {
		st.RemoteVersion = chk.Version
	}
	return st
}

// List returns every container's status: updates first, then by name.
func (s *Service) List(ctx context.Context) ([]Status, error) {
	containers, err := s.st.Containers(ctx, "")
	if err != nil {
		return nil, err
	}
	checks, err := s.st.ImageChecks(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(containers))
	for _, c := range containers {
		out = append(out, StatusOf(c, checks))
	}
	rank := func(s string) int {
		switch s {
		case StatusUpdate:
			return 0
		case StatusError:
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := rank(out[i].Status), rank(out[j].Status); ri != rj {
			return ri < rj
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// announce fills in versions of new digests and sends one message listing
// every container with an update not announced before.
func (s *Service) announce(ctx context.Context) {
	containers, err := s.st.Containers(ctx, "")
	if err != nil {
		return
	}
	checks, err := s.st.ImageChecks(ctx)
	if err != nil {
		return
	}
	systems := map[string]store.System{}
	if list, err := s.st.Systems(ctx); err == nil {
		for _, sys := range list {
			systems[sys.ID] = sys
		}
	}
	var fresh []Status
	for _, c := range containers {
		st := StatusOf(c, checks)
		if st.Status != StatusUpdate || c.UpdateNotified == st.RemoteDigest {
			continue
		}
		chk := checks[st.Ref]
		if chk.VersionDigest != chk.Digest {
			chk = s.fetchVersion(ctx, c, chk, systems[c.SystemID].Arch)
			checks[st.Ref] = chk
			st = StatusOf(c, checks)
		}
		fresh = append(fresh, st)
		if err := s.st.SetUpdateNotified(ctx, c.ID, st.RemoteDigest); err != nil {
			s.log.Warn("record update notice", "err", err)
		}
	}
	if len(fresh) == 0 {
		return
	}
	s.log.Info("image updates found", "count", len(fresh))
	set := s.Settings(ctx)
	if !set.Notify || s.notify == nil {
		return
	}
	ids := set.Channels
	if len(ids) == 0 {
		ids = s.notify.DefaultChannels(ctx)
	}
	if len(ids) == 0 {
		return
	}
	s.notify.Dispatch(context.WithoutCancel(ctx), ids, 0, message(fresh, systems, s.link()))
}

// fetchVersion reads the version label of a new digest, once per digest.
func (s *Service) fetchVersion(ctx context.Context, c store.Container, chk store.ImageCheck, arch string) store.ImageCheck {
	ref, _ := registry.ParseRef(c.ImageRef)
	if arch == "arm" {
		arch = "arm/v7"
	}
	if arch == "" {
		arch = "amd64"
	}
	vctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	v, err := s.Lookup.Version(vctx, ref, chk.Digest, arch)
	if err != nil {
		s.log.Debug("image version", "image", ref.Short(), "err", err)
	}
	chk.Version, chk.VersionDigest = v, chk.Digest
	if err := s.st.SaveImageCheck(ctx, chk); err != nil {
		s.log.Warn("save image version", "err", err)
	}
	return chk
}

func (s *Service) link() string {
	if s.BaseURL == nil {
		return ""
	}
	if b := s.BaseURL(); b != "" {
		return b + "/updates"
	}
	return ""
}

// message lists new updates: "nginx:1.27 (1.27.3 → 1.27.4) for web on nas".
func message(list []Status, systems map[string]store.System, link string) notify.Message {
	title := "Image update available for " + list[0].Name
	if len(list) > 1 {
		title = fmt.Sprintf("%d image updates available", len(list))
	}
	lines := make([]string, 0, len(list))
	for _, st := range list {
		line := st.Image
		if st.LocalVersion != "" && st.RemoteVersion != "" && st.LocalVersion != st.RemoteVersion {
			line += " (" + st.LocalVersion + " → " + st.RemoteVersion + ")"
		} else if st.RemoteVersion != "" {
			line += " (" + st.RemoteVersion + ")"
		}
		line += " for " + st.Name
		if sys, ok := systems[st.SystemID]; ok {
			line += " on " + sys.Name
		}
		lines = append(lines, "• "+line)
	}
	slices.Sort(lines)
	return notify.Message{Kind: "update", Title: title, Body: strings.Join(lines, "\n"), Link: link, Time: time.Now()}
}

func (s *Service) publish() {
	if s.live == nil {
		return
	}
	running, last := s.Running()
	s.live.Publish("", "updates.changed", map[string]any{"running": running, "lastRun": unixMilli(last)})
}

func unixMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
