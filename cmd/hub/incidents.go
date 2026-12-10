package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/api"
	"github.com/aljaz-h/mindon/internal/hub/incidents"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/hub/logstore"
	"github.com/aljaz-h/mindon/internal/hub/monitor"
	"github.com/aljaz-h/mindon/internal/hub/notify"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/rules"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/logparse"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// startIncidents wires rules → alerts → incidents and returns the manager.
func startIncidents(ctx context.Context, st *store.Store, in *ingest.Service, rl *relay.Relay, ls *logstore.Store,
	notifier *notify.Notifier, broker *live.Broker, eng *monitor.Engine, srv *api.Server, log *slog.Logger) (*incidents.Manager, *rules.Engine, error) {
	if err := rules.SeedDefaults(ctx, st); err != nil {
		return nil, nil, err
	}
	mgr := incidents.New(st, notifier, broker, log)
	mgr.BaseURL = srv.BaseURL
	mgr.Correlator = incidents.NewCorrelator(st, containerLogs(st, rl, ls))
	rules.HookMonitors(eng, mgr, log)
	re := rules.New(st, mgr, in.Snapshot, func(id string) bool { return id == LocalSystemID || rl.Online(id) }, log)
	go re.Run(ctx, 10*time.Second)
	go mgr.Run(ctx, 30*time.Second)
	return mgr, re, nil
}

// containerLogs reads a container's lines around an incident: from the agent
// (Docker keeps logs of stopped containers), else from stored logs.
func containerLogs(st *store.Store, rl *relay.Relay, ls *logstore.Store) incidents.LogSource {
	return func(ctx context.Context, systemID string, containerID int64, from, to int64) ([]incidents.LogEntry, error) {
		if c, err := st.Container(ctx, containerID); err == nil && c.DockerID != "" && rl.Online(systemID) {
			if out := fetchLogs(ctx, rl, systemID, c.DockerID, from, to); len(out) > 0 {
				return out, nil
			}
		}
		if ls == nil {
			return nil, nil
		}
		res, err := ls.Search(ctx, logstore.Query{Containers: []int64{containerID}, From: from, To: to, Limit: 1000})
		if err != nil {
			return nil, err
		}
		out := make([]incidents.LogEntry, 0, len(res.Lines))
		for _, l := range res.Lines {
			out = append(out, incidents.LogEntry{TS: l.TS, Stream: l.Stream, Level: l.Level, Msg: l.Msg})
		}
		return out, nil
	}
}

func fetchLogs(ctx context.Context, rl *relay.Relay, systemID, dockerID string, from, to int64) []incidents.LogEntry {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	var out []incidents.LogEntry
	done := make(chan struct{})
	var once sync.Once
	stop, err := rl.Subscribe(ctx, systemID, protocol.LogsSubscribe{DockerID: dockerID, Since: from, Tail: 1000, Follow: false}, func(ch protocol.LogsChunk) {
		mu.Lock()
		for _, l := range ch.Lines {
			if l.TS > to {
				continue
			}
			lvl := l.Level
			if lvl == "" {
				lvl = logparse.Detect(l.Stream, l.Msg)
			}
			out = append(out, incidents.LogEntry{TS: l.TS, Stream: l.Stream, Level: lvl, Msg: l.Msg})
		}
		mu.Unlock()
		if ch.End {
			once.Do(func() { close(done) })
		}
	})
	if err != nil {
		return nil
	}
	defer stop()
	select {
	case <-done:
	case <-ctx.Done():
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]incidents.LogEntry(nil), out...)
}
