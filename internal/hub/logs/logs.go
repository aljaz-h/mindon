// Package logs connects container log streams to browsers, to storage and
// to pattern alerts.
//
// Browser tabs get their own short-lived streams (tail + follow). Storage and
// alerts need logs even when nobody is watching, so the service keeps a
// "follower" stream open for every running container that has storage on or
// an alert rule pointing at it.
package logs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/logstore"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/logparse"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// Settings are the global storage settings.
type Settings struct {
	RetentionDays int `json:"retentionDays"`
	DailyCapMB    int `json:"dailyCapMB"`
}

// DefaultSettings apply until an admin changes them.
var DefaultSettings = Settings{RetentionDays: 7, DailyCapMB: 500}

const (
	kvRetention = "logs.retention_days"
	kvCap       = "logs.daily_cap_mb"

	reconcileEvery = 10 * time.Second
	writeEvery     = time.Second
	writeBatch     = 5000
	firstSince     = time.Hour // how far back a new follower starts
)

// Service is the logs pipeline.
type Service struct {
	st     *store.Store
	relay  *relay.Relay
	ls     *logstore.Store
	ingest *ingest.Service
	log    *slog.Logger
	// OnAlert is called when a pattern alert fires (notifications).
	OnAlert func(ctx context.Context, title, body string)

	writes  chan []logstore.Line
	dropped int64
	kick    chan struct{}

	mu        sync.Mutex
	settings  Settings
	followers map[string]*follower
	rules     []*rule
}

// New creates the service. Call Run to start background work.
func New(st *store.Store, rl *relay.Relay, ls *logstore.Store, in *ingest.Service, log *slog.Logger) *Service {
	return &Service{st: st, relay: rl, ls: ls, ingest: in, log: log,
		writes: make(chan []logstore.Line, 512), kick: make(chan struct{}, 1),
		settings: DefaultSettings, followers: map[string]*follower{}}
}

// Store exposes the log store for searches.
func (s *Service) Store() *logstore.Store { return s.ls }

// Run loads settings and keeps followers in line with what is configured
// until ctx ends.
func (s *Service) Run(ctx context.Context) {
	if set, err := s.loadSettings(ctx); err == nil {
		s.mu.Lock()
		s.settings = set
		s.mu.Unlock()
		s.ls.SetCap(int64(set.DailyCapMB) << 20)
	}
	if err := s.ReloadRules(ctx); err != nil {
		s.log.Warn("load log alerts", "err", err)
	}
	s.relay.OnLink(func(string, bool) { s.Reconcile() })
	go s.writer(ctx)
	t := time.NewTicker(reconcileEvery)
	defer t.Stop()
	for {
		s.reconcile(ctx)
		select {
		case <-ctx.Done():
			s.stopAll()
			return
		case <-t.C:
		case <-s.kick:
		}
	}
}

// Reconcile asks for followers to be checked soon (after settings change).
func (s *Service) Reconcile() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Settings returns the current storage settings.
func (s *Service) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// SetSettings validates and saves storage settings.
func (s *Service) SetSettings(ctx context.Context, set Settings) error {
	if set.RetentionDays < 1 || set.RetentionDays > 365 {
		return errors.New("keep logs between 1 and 365 days")
	}
	if set.DailyCapMB < 0 || set.DailyCapMB > 1<<20 {
		return errors.New("the daily cap must be between 0 (no limit) and 1048576 MB")
	}
	if err := s.st.SetKV(ctx, kvRetention, strconv.Itoa(set.RetentionDays)); err != nil {
		return err
	}
	if err := s.st.SetKV(ctx, kvCap, strconv.Itoa(set.DailyCapMB)); err != nil {
		return err
	}
	s.mu.Lock()
	s.settings = set
	s.mu.Unlock()
	s.ls.SetCap(int64(set.DailyCapMB) << 20)
	return nil
}

func (s *Service) loadSettings(ctx context.Context) (Settings, error) {
	set := DefaultSettings
	if v, err := s.st.GetKV(ctx, kvRetention); err == nil {
		if n, err := strconv.Atoi(v); err == nil {
			set.RetentionDays = n
		}
	}
	if v, err := s.st.GetKV(ctx, kvCap); err == nil {
		if n, err := strconv.Atoi(v); err == nil {
			set.DailyCapMB = n
		}
	}
	return set, nil
}

// Prune deletes day files past retention.
func (s *Service) Prune(now time.Time) {
	deleted, err := s.ls.Prune(now, s.Settings().RetentionDays)
	if err != nil {
		s.log.Warn("prune logs", "err", err)
	}
	if len(deleted) > 0 {
		s.log.Info("deleted old log files", "days", deleted)
	}
}

// Label fills in the level of each line.
func Label(lines []protocol.LogLine) {
	for i := range lines {
		lines[i].Level = logparse.Detect(lines[i].Stream, lines[i].Msg)
	}
}

// Target is a container a stream can be opened for.
type Target struct {
	Container store.Container
	System    store.System
}

// Resolve finds a container and its system, using the latest live sample for
// the Docker id (it changes when a container is recreated).
func (s *Service) Resolve(ctx context.Context, containerID int64) (Target, error) {
	c, err := s.st.Container(ctx, containerID)
	if err != nil {
		return Target{}, err
	}
	sys, err := s.st.System(ctx, c.SystemID)
	if err != nil {
		return Target{}, err
	}
	for _, lc := range s.ingest.Snapshot(c.SystemID).Containers {
		if lc.Name == c.Name {
			c.DockerID, c.State = lc.DockerID, lc.State
		}
	}
	return Target{Container: c, System: sys}, nil
}

// Live opens a browser stream: the last tail lines (or everything since a
// time), then new lines as they come. fn must not block.
func (s *Service) Live(ctx context.Context, containerID int64, tail int, since int64, fn func(protocol.LogsChunk)) (func(), error) {
	t, err := s.Resolve(ctx, containerID)
	if err != nil {
		return nil, err
	}
	if t.Container.State == store.StateRemoved {
		return nil, errors.New("the container no longer exists")
	}
	if !t.System.IsLocal && !t.System.HasFeature(protocol.FeatureLogs) && t.System.AgentVersion != "" {
		return nil, fmt.Errorf("the agent on %s is too old to stream logs: update it", t.System.Name)
	}
	req := protocol.LogsSubscribe{DockerID: t.Container.DockerID, Tail: tail, Since: since, Follow: true, Colors: true}
	return s.relay.Subscribe(ctx, t.System.ID, req, func(c protocol.LogsChunk) {
		Label(c.Lines)
		fn(c)
	})
}

// enqueue hands lines to the writer without blocking the agent's read loop.
func (s *Service) enqueue(lines []logstore.Line) {
	select {
	case s.writes <- lines:
	default:
		s.mu.Lock()
		s.dropped += int64(len(lines))
		s.mu.Unlock()
	}
}

// writer batches lines into the log store about once a second.
func (s *Service) writer(ctx context.Context) {
	t := time.NewTicker(writeEvery)
	defer t.Stop()
	var batch []logstore.Line
	flush := func() {
		if len(batch) == 0 {
			return
		}
		res, err := s.ls.Append(context.WithoutCancel(ctx), batch)
		batch = batch[:0]
		if err != nil {
			s.log.Warn("store logs", "err", err)
			return
		}
		for _, d := range res.NewlyCapped {
			s.ingest.AddEvent(ctx, store.Event{Source: "logs", Kind: "logs.capped", Severity: "warn",
				Text: fmt.Sprintf("Log storage reached its daily cap of %d MB for %s; new lines are not stored until tomorrow", s.Settings().DailyCapMB, d)})
		}
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case ls := <-s.writes:
			batch = append(batch, ls...)
			if len(batch) >= writeBatch {
				flush()
			}
		case <-t.C:
			flush()
		}
	}
}
