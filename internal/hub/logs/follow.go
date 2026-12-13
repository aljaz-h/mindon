package logs

import (
	"context"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/logstore"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// follower keeps one container's log stream open for storage and alerts.
type follower struct {
	key         string
	systemID    string
	containerID int64
	name        string
	dockerID    string
	cancel      context.CancelFunc

	mu    sync.Mutex
	store bool
	rules []*rule
	// Resuming without duplicates or gaps: last is the newest line time seen
	// and atLast how many lines had exactly that time (bursts share a
	// millisecond). A new stream starts at last, drops what came before it
	// and skips atLast lines at last; once past that it keeps every line,
	// including stderr lines that arrive slightly out of order.
	last     int64
	atLast   int
	resume   int64
	skip     int
	caughtUp bool
}

func (f *follower) config() (bool, []*rule) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.store, f.rules
}

type want struct {
	systemID    string
	containerID int64
	name        string
	dockerID    string
	store       bool
	rules       []*rule
}

// reconcile starts and stops followers to match settings and container state.
func (s *Service) reconcile(ctx context.Context) {
	systems, err := s.st.Systems(ctx)
	if err != nil {
		return
	}
	overrides, err := s.st.LogStorageOverrides(ctx)
	if err != nil {
		return
	}
	s.mu.Lock()
	rules := s.rules
	s.mu.Unlock()

	wanted := map[string]want{}
	for _, sys := range systems {
		if !s.relay.Online(sys.ID) {
			continue
		}
		for _, c := range s.ingest.Snapshot(sys.ID).Containers {
			if c.State != "running" || c.ID == 0 {
				continue
			}
			w := want{systemID: sys.ID, containerID: c.ID, name: c.Name, dockerID: c.DockerID, store: sys.LogStorage}
			switch overrides[sys.ID][c.Name] {
			case "on":
				w.store = true
			case "off":
				w.store = false
			}
			for _, r := range rules {
				if r.matches(sys.ID, c.Name) {
					w.rules = append(w.rules, r)
				}
			}
			if w.store || len(w.rules) > 0 {
				wanted[sys.ID+"/"+c.Name] = w
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for key, f := range s.followers {
		w, ok := wanted[key]
		if !ok || w.dockerID != f.dockerID {
			f.cancel()
			delete(s.followers, key)
		}
	}
	for key, w := range wanted {
		if f, ok := s.followers[key]; ok {
			f.mu.Lock()
			f.store, f.rules = w.store, w.rules
			f.mu.Unlock()
			continue
		}
		fctx, cancel := context.WithCancel(ctx)
		f := &follower{key: key, systemID: w.systemID, containerID: w.containerID, name: w.name, dockerID: w.dockerID,
			cancel: cancel, store: w.store, rules: w.rules}
		s.followers[key] = f
		go s.follow(fctx, f)
	}
}

func (s *Service) stopAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, f := range s.followers {
		f.cancel()
		delete(s.followers, k)
	}
}

// Following reports how many containers are followed (for tests and stats).
func (s *Service) Following() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.followers)
}

// follow keeps a stream open, resuming after the last line it saw whenever
// the stream ends (container restarted, agent reconnected).
func (s *Service) follow(ctx context.Context, f *follower) {
	f.mu.Lock()
	// After a hub restart the count at the newest stored time is unknown, so
	// start just after it.
	f.last = s.ls.Last(ctx, f.containerID, time.Now())
	f.atLast = 0
	f.mu.Unlock()
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		since := f.startStream()
		if min := time.Now().Add(-firstSince).UnixMilli(); since < min {
			since = min
		}
		ended := make(chan string, 1)
		cancel, err := s.relay.Subscribe(ctx, f.systemID, protocol.LogsSubscribe{DockerID: f.dockerID, Since: since, Follow: true}, func(c protocol.LogsChunk) {
			s.onChunk(ctx, f, c)
			if c.End {
				select {
				case ended <- c.Error:
				default:
				}
			}
		})
		if err == nil {
			start := time.Now()
			select {
			case <-ctx.Done():
				cancel()
				return
			case reason := <-ended:
				if reason != "" {
					s.log.Debug("log follower ended", "container", f.key, "reason", reason)
				}
			}
			cancel()
			if time.Since(start) > time.Minute {
				backoff = 2 * time.Second
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

// onChunk runs on the agent's read loop: it must stay quick.
func (s *Service) onChunk(ctx context.Context, f *follower, c protocol.LogsChunk) {
	if len(c.Lines) == 0 {
		return
	}
	Label(c.Lines)
	keep, rules := f.config()
	var out []logstore.Line
	if keep {
		out = make([]logstore.Line, 0, len(c.Lines))
	}
	f.mu.Lock()
	lines := f.fresh(c.Lines)
	f.mu.Unlock()
	for _, l := range lines {
		if keep {
			out = append(out, logstore.Line{ContainerID: f.containerID, TS: l.TS, Stream: l.Stream, Level: l.Level, Msg: l.Msg})
		}
		for _, r := range rules {
			r.observe(ctx, s, f, l)
		}
	}
	if len(out) > 0 {
		s.enqueue(out)
	}
}

// startStream prepares for a new log stream and returns where it starts.
func (f *follower) startStream() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resume, f.skip, f.caughtUp = f.last, f.atLast, false
	if f.atLast == 0 {
		return f.last + 1
	}
	return f.last
}

// fresh drops the lines a new stream repeats from before a reconnect and
// records the newest time seen. Callers hold f.mu.
func (f *follower) fresh(lines []protocol.LogLine) []protocol.LogLine {
	out := lines[:0:0]
	for _, l := range lines {
		if !f.caughtUp {
			if l.TS < f.resume {
				continue
			}
			if l.TS == f.resume && f.skip > 0 {
				f.skip--
				continue
			}
			f.caughtUp = true
		}
		switch {
		case l.TS > f.last:
			f.last, f.atLast = l.TS, 1
		case l.TS == f.last:
			f.atLast++
		}
		out = append(out, l)
	}
	return out
}
