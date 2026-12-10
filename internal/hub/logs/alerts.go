package logs

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// rule is a compiled log alert with its per-container match windows.
type rule struct {
	store.LogAlert
	re *regexp.Regexp

	mu    sync.Mutex
	hits  map[int64][]int64 // container id -> match timestamps inside the window
	fired int64             // wall clock, unix ms
}

func (r *rule) matches(systemID, name string) bool {
	return r.Enabled && (r.SystemID == "" || r.SystemID == systemID) && (r.ContainerName == "" || r.ContainerName == name)
}

// Compile validates a rule's pattern.
func Compile(pattern string) (*regexp.Regexp, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid pattern: %w", err)
	}
	return re, nil
}

// ReloadRules reads alert rules from the database.
func (s *Service) ReloadRules(ctx context.Context) error {
	list, err := s.st.LogAlerts(ctx)
	if err != nil {
		return err
	}
	rules := make([]*rule, 0, len(list))
	for _, a := range list {
		re, err := Compile(a.Pattern)
		if err != nil {
			s.log.Warn("skipping log alert with a bad pattern", "alert", a.Name, "err", err)
			continue
		}
		rules = append(rules, &rule{LogAlert: a, re: re, hits: map[int64][]int64{}, fired: a.LastFiredAt})
	}
	s.mu.Lock()
	s.rules = rules
	s.mu.Unlock()
	s.Reconcile()
	return nil
}

// observe counts a matching line and fires when the threshold is reached.
// Lines older than the window (replayed history) are ignored so a new
// follower does not fire on old news.
func (r *rule) observe(ctx context.Context, s *Service, f *follower, l protocol.LogLine) {
	window := int64(r.WindowSec) * 1000
	now := time.Now().UnixMilli()
	if l.TS < now-window || !r.re.MatchString(l.Msg) {
		return
	}
	r.mu.Lock()
	hits := r.hits[f.containerID]
	cut := 0
	for cut < len(hits) && hits[cut] < l.TS-window {
		cut++
	}
	hits = append(hits[cut:], l.TS)
	fire := len(hits) >= max(r.Threshold, 1) && now-r.fired >= int64(r.CooldownSec)*1000
	if fire {
		r.fired = now
		r.hits[f.containerID] = nil
	} else {
		r.hits[f.containerID] = hits
	}
	count := len(hits)
	r.mu.Unlock()
	if fire {
		go s.fire(context.WithoutCancel(ctx), r, f, count, l)
	}
}

func (s *Service) fire(ctx context.Context, r *rule, f *follower, count int, l protocol.LogLine) {
	_ = s.st.MarkLogAlertFired(ctx, r.ID, time.Now().UnixMilli())
	sysName := f.systemID
	if sys, err := s.st.System(ctx, f.systemID); err == nil {
		sysName = sys.Name
	}
	text := fmt.Sprintf("Pattern alert “%s” fired %d× in %s on %s (%s)", r.Name, count, window(r.WindowSec), f.name, sysName)
	ref, _ := json.Marshal(map[string]any{"alertId": r.ID, "pattern": r.Pattern, "line": truncate(l.Msg, 300), "lineTs": l.TS})
	s.ingest.AddEvent(ctx, store.Event{SystemID: f.systemID, ContainerID: f.containerID, Source: "logs", Kind: "logs.alert",
		Severity: "bad", Text: text, Ref: string(ref)})
	s.log.Info("log alert fired", "alert", r.Name, "container", f.key, "count", count)
	if s.OnAlert != nil {
		s.OnAlert(ctx, fmt.Sprintf("Log alert: %s", r.Name), fmt.Sprintf("Matched %d× in %s on %s (%s)\n%s", count, window(r.WindowSec), f.name, sysName, truncate(l.Msg, 300)))
	}
}

func window(sec int) string {
	switch {
	case sec%3600 == 0:
		return fmt.Sprintf("%dh", sec/3600)
	case sec%60 == 0:
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%ds", sec)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
