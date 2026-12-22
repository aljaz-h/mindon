// Package ingest receives agent messages, stores them, keeps the latest
// sample of every system in memory and pushes live updates to browsers.
package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// LiveContainer is a container's latest sample with its database id.
type LiveContainer struct {
	ID int64 `json:"id"`
	protocol.ContainerStat
}

// Snapshot is the latest known state of one system.
type Snapshot struct {
	SystemID     string                `json:"systemId"`
	HostTS       int64                 `json:"hostTs"`
	Host         *protocol.HostMetrics `json:"host"`
	ContainersTS int64                 `json:"containersTs"`
	Containers   []LiveContainer       `json:"containers"`
}

// ContainerCounts summarises container states.
type ContainerCounts struct {
	Total      int `json:"total"`
	Running    int `json:"running"`
	Stopped    int `json:"stopped"`
	Restarting int `json:"restarting"`
	Unhealthy  int `json:"unhealthy"`
}

// Counts summarises the snapshot's containers.
func (s *Snapshot) Counts() ContainerCounts {
	var c ContainerCounts
	for _, ct := range s.Containers {
		c.Total++
		switch {
		case CrashLooping(ct.ContainerStat):
			c.Restarting++
		case ct.State == "running":
			c.Running++
		default:
			c.Stopped++
		}
		if ct.Health == "unhealthy" {
			c.Unhealthy++
		}
	}
	return c
}

// CrashLooping reports whether a container is restarting, or running but
// restarted recently: Docker shows a crash loop as "running" most of the time.
func CrashLooping(c protocol.ContainerStat) bool {
	if c.State == "restarting" {
		return true
	}
	return c.State == "running" && c.RestartCount > 0 && c.StartedAt > 0 &&
		time.Since(time.Unix(c.StartedAt, 0)) < 15*time.Minute
}

// Service is the ingest pipeline.
type Service struct {
	st   *store.Store
	live *live.Broker
	log  *slog.Logger

	mu      sync.RWMutex
	snaps   map[string]*Snapshot
	health  map[string]string                      // systemID/name -> last health
	images  map[string]map[string]store.ImageState // systemID -> name -> image
	started time.Time

	detailMu sync.Mutex
	detail   map[string]*detailAcc // systemID -> the minute being collected

	coresMu sync.Mutex
	cores   map[string]int // systemID -> logical CPUs, from its hello

	pausedMu sync.RWMutex
	paused   map[string]bool
}

// LoadPaused reads which servers are paused; call once at start.
func (s *Service) LoadPaused(ctx context.Context) error {
	systems, err := s.st.Systems(ctx)
	if err != nil {
		return err
	}
	s.pausedMu.Lock()
	defer s.pausedMu.Unlock()
	for _, x := range systems {
		s.paused[x.ID] = x.Paused
	}
	return nil
}

// SetPaused starts or stops dropping a server's samples. A paused server's
// live view is cleared, so nothing stale is shown or alerted on.
func (s *Service) SetPaused(systemID string, paused bool) {
	s.pausedMu.Lock()
	s.paused[systemID] = paused
	s.pausedMu.Unlock()
	if paused {
		s.mu.Lock()
		delete(s.snaps, systemID)
		s.mu.Unlock()
	}
}

func (s *Service) isPaused(systemID string) bool {
	s.pausedMu.RLock()
	defer s.pausedMu.RUnlock()
	return s.paused[systemID]
}

// detailAcc averages one minute of detail samples before they are stored.
type detailAcc struct {
	bucket int64
	sums   map[string]float64
	counts map[string]int
}

// New creates the ingest service.
func New(st *store.Store, broker *live.Broker, log *slog.Logger) *Service {
	return &Service{st: st, live: broker, log: log, snaps: map[string]*Snapshot{}, health: map[string]string{},
		images: map[string]map[string]store.ImageState{}, started: time.Now(), detail: map[string]*detailAcc{}, paused: map[string]bool{}, cores: map[string]int{}}
}

// Snapshot returns a copy of a system's latest state.
func (s *Service) Snapshot(systemID string) Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sn, ok := s.snaps[systemID]; ok {
		cp := *sn
		cp.Containers = make([]LiveContainer, len(sn.Containers))
		copy(cp.Containers, sn.Containers)
		return cp
	}
	return Snapshot{SystemID: systemID, Containers: []LiveContainer{}}
}

// Forget drops a deleted system's state.
func (s *Service) Forget(systemID string) {
	s.mu.Lock()
	delete(s.snaps, systemID)
	delete(s.images, systemID)
	s.mu.Unlock()
}

func (s *Service) snap(systemID string) *Snapshot {
	sn, ok := s.snaps[systemID]
	if !ok {
		sn = &Snapshot{SystemID: systemID, Containers: []LiveContainer{}}
		s.snaps[systemID] = sn
	}
	return sn
}

// Hello records an agent's system information and marks it online.
func (s *Service) Hello(ctx context.Context, systemID string, h protocol.Hello) error {
	prev, _ := s.st.System(ctx, systemID)
	if err := s.st.UpdateSystemInfo(ctx, systemID, h); err != nil {
		return fmt.Errorf("update system info: %w", err)
	}
	s.coresMu.Lock()
	s.cores[systemID] = h.Cores
	s.coresMu.Unlock()
	sys, err := s.st.System(ctx, systemID)
	if err != nil {
		return err
	}
	s.live.Publish("", "system.update", sys)
	// No event for the built-in agent, for a repeated hello, or for agents
	// simply reconnecting after the hub itself restarted.
	if sys.IsLocal || prev.Status == "online" || (prev.Status == "offline" && time.Since(s.started) < 90*time.Second) {
		return nil
	}
	text := sys.Name + " agent connected"
	switch prev.Status {
	case "pending":
		text = sys.Name + " added: " + describe(h)
	case "offline":
		text = sys.Name + " agent reconnected"
	}
	s.addEvent(ctx, store.Event{SystemID: systemID, Source: "agent", Kind: "agent.connected", Severity: "ok", Text: text})
	return nil
}

func describe(h protocol.Hello) string {
	parts := []string{}
	if h.CPUModel != "" {
		parts = append(parts, h.CPUModel)
	}
	if h.Cores > 0 {
		parts = append(parts, fmt.Sprintf("%d cores", h.Cores))
	}
	if h.RAMBytes > 0 {
		parts = append(parts, fmt.Sprintf("%.0f GB RAM", float64(h.RAMBytes)/(1<<30)))
	}
	if len(parts) == 0 {
		return "agent connected"
	}
	return strings.Join(parts, " · ")
}

// Disconnected marks a remote system offline.
func (s *Service) Disconnected(ctx context.Context, systemID string) {
	if err := s.st.SetSystemStatus(ctx, systemID, "offline"); err != nil {
		s.log.Warn("mark offline", "system", systemID, "err", err)
		return
	}
	sys, err := s.st.System(ctx, systemID)
	if err != nil {
		return
	}
	s.live.Publish("", "system.update", sys)
	s.addEvent(ctx, store.Event{SystemID: systemID, Source: "agent", Kind: "agent.disconnected", Severity: "warn", Text: sys.Name + " agent disconnected"})
}

// Handle stores one agent message.
func (s *Service) Handle(ctx context.Context, systemID string, env protocol.Envelope) error {
	ts := env.TS
	if ts == 0 || ts > time.Now().Add(time.Minute).UnixMilli() {
		ts = time.Now().UnixMilli() // never trust a clock from the future
	}
	if s.isPaused(systemID) && (env.Type == protocol.TypeMetricsHost || env.Type == protocol.TypeMetricsContainers) {
		return nil // paused: the agent stays connected, its samples are dropped
	}
	switch env.Type {
	case protocol.TypeMetricsHost:
		var m protocol.HostMetrics
		if err := env.Decode(&m); err != nil {
			return err
		}
		return s.hostMetrics(ctx, systemID, ts, m)
	case protocol.TypeMetricsContainers:
		var m protocol.ContainerMetrics
		if err := env.Decode(&m); err != nil {
			return err
		}
		return s.containerMetrics(ctx, systemID, ts, m)
	case protocol.TypeDockerEvent:
		var e protocol.DockerEvent
		if err := env.Decode(&e); err != nil {
			return err
		}
		s.dockerEvent(ctx, systemID, e)
		return nil
	default:
		s.log.Debug("ignoring message", "type", env.Type, "system", systemID)
		return nil
	}
}

func (s *Service) hostMetrics(ctx context.Context, systemID string, ts int64, m protocol.HostMetrics) error {
	if err := s.st.SaveHostMetrics(ctx, systemID, ts, m); err != nil {
		return err
	}
	if len(m.Detail) > 0 {
		s.addDetail(ctx, systemID, ts, m.Detail)
		// Detail series go to the store only: browsers fetch them when a
		// detail chart opens, so live updates stay small.
		m.Detail = nil
	}
	s.mu.Lock()
	sn := s.snap(systemID)
	if ts < sn.HostTS { // late sample replayed after a reconnect: store only
		s.mu.Unlock()
		return nil
	}
	sn.HostTS, sn.Host = ts, &m
	s.mu.Unlock()
	s.live.Publish("", "system.metrics", map[string]any{"systemId": systemID, "ts": ts, "host": m})
	return nil
}

// coresOf is a server's CPU count: from its last hello, else as stored.
func (s *Service) coresOf(ctx context.Context, systemID string) int {
	s.coresMu.Lock()
	defer s.coresMu.Unlock()
	if n := s.cores[systemID]; n > 0 {
		return n
	}
	sys, err := s.st.System(ctx, systemID)
	if err != nil || sys.Cores < 1 {
		return 1
	}
	s.cores[systemID] = sys.Cores
	return sys.Cores
}

func (s *Service) containerMetrics(ctx context.Context, systemID string, ts int64, m protocol.ContainerMetrics) error {
	// Agents send CPU the way Docker counts it (100 = one core). Everything
	// past this point is a share of the whole server, 0-100.
	if n := s.coresOf(ctx, systemID); n > 1 {
		for i := range m.Containers {
			m.Containers[i].CPU /= float64(n)
		}
	}
	changed := s.imageChanges(ctx, systemID, m)
	ids, err := s.st.SaveContainerMetrics(ctx, systemID, ts, m)
	if err != nil {
		return err
	}
	for _, ch := range changed {
		ch.ContainerID = ids[ch.name]
		s.addEvent(ctx, ch.Event)
	}
	list := make([]LiveContainer, 0, len(m.Containers))
	for _, c := range m.Containers {
		list = append(list, LiveContainer{ID: ids[c.Name], ContainerStat: c})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Mem > list[j].Mem })

	s.mu.Lock()
	sn := s.snap(systemID)
	if ts < sn.ContainersTS {
		s.mu.Unlock()
		return nil
	}
	sn.ContainersTS, sn.Containers = ts, list
	counts := sn.Counts()
	s.mu.Unlock()

	s.live.Publish("", "system.containers", map[string]any{"systemId": systemID, "ts": ts, "containers": list, "counts": counts})
	return nil
}

type imageChange struct {
	store.Event
	name string
}

// imageChanges finds containers now running a different image than last
// time: an update (pull and recreate, compose up, Watchtower) or a new tag.
// The first sample after a hub start is compared with the database.
func (s *Service) imageChanges(ctx context.Context, systemID string, m protocol.ContainerMetrics) []imageChange {
	s.mu.Lock()
	known, ok := s.images[systemID]
	s.mu.Unlock()
	if !ok {
		var err error
		if known, err = s.st.ContainerImages(ctx, systemID); err != nil {
			return nil
		}
	}
	next := make(map[string]store.ImageState, len(known))
	maps.Copy(next, known)
	var out []imageChange
	for _, c := range m.Containers {
		if c.ImageID == "" {
			continue
		}
		cur := store.ImageState{ImageRef: c.ImageRef, ImageID: c.ImageID, Version: c.ImageVersion, RepoDigests: c.RepoDigests}
		if cur.ImageRef == "" {
			cur.ImageRef = known[c.Name].ImageRef
		}
		prev := known[c.Name]
		next[c.Name] = cur
		if prev.ImageID == "" || prev.ImageID == cur.ImageID {
			continue
		}
		out = append(out, imageChange{name: c.Name, Event: imageEvent(systemID, c.Name, prev, cur)})
	}
	s.mu.Lock()
	s.images[systemID] = next
	s.mu.Unlock()
	return out
}

func imageEvent(systemID, name string, prev, cur store.ImageState) store.Event {
	from, to := imageLabel(prev), imageLabel(cur)
	if prev.ImageRef == cur.ImageRef && prev.Version != "" && cur.Version != "" && prev.Version != cur.Version {
		from, to = prev.Version, cur.Version
	}
	text := fmt.Sprintf("Container %s updated: %s → %s", name, from, to)
	if prev.ImageRef == cur.ImageRef && (from == to || prev.Version == "" || cur.Version == "") {
		text = fmt.Sprintf("Container %s updated to a new %s image", name, cur.ImageRef)
		if cur.Version != "" {
			text += " (" + cur.Version + ")"
		}
	}
	ref, _ := json.Marshal(map[string]string{"fromImage": prev.ImageRef, "toImage": cur.ImageRef, "fromVersion": prev.Version,
		"toVersion": cur.Version, "fromId": shortID(prev.ImageID), "toId": shortID(cur.ImageID)})
	return store.Event{TS: time.Now().UnixMilli(), SystemID: systemID, Source: "container", Kind: "container.image_updated",
		Severity: "info", Text: text, Ref: string(ref)}
}

func imageLabel(st store.ImageState) string {
	switch {
	case st.ImageRef != "" && st.Version != "":
		return st.ImageRef + " (" + st.Version + ")"
	case st.ImageRef != "":
		return st.ImageRef
	}
	return shortID(st.ImageID)
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	return id[:min(12, len(id))]
}

// ForgetImages drops a system's remembered images (tests, deleted systems).
func (s *Service) ForgetImages(systemID string) {
	s.mu.Lock()
	delete(s.images, systemID)
	s.mu.Unlock()
}

func (s *Service) dockerEvent(ctx context.Context, systemID string, e protocol.DockerEvent) {
	key := systemID + "/" + e.Name
	ev := store.Event{TS: e.Time, SystemID: systemID, Source: "container", Kind: "container." + e.Action}
	name := e.Name
	switch e.Action {
	case "start":
		ev.Severity, ev.Text = "info", "Container "+name+" started"
	case "restart":
		ev.Severity, ev.Text = "warn", "Container "+name+" restarted"
	case "die":
		if e.ExitCode == "" || e.ExitCode == "0" {
			ev.Severity, ev.Text = "info", "Container "+name+" stopped"
		} else {
			ev.Severity, ev.Text = "bad", fmt.Sprintf("Container %s exited (code %s)", name, e.ExitCode)
		}
	case "oom":
		ev.Severity, ev.Text = "bad", "Container "+name+" ran out of memory (OOMKilled)"
	case "create":
		ev.Severity, ev.Text = "info", "Container "+name+" created from "+e.Image
	case "destroy":
		ev.Severity, ev.Text = "info", "Container "+name+" removed"
	case "pause", "unpause":
		ev.Severity, ev.Text = "info", "Container "+name+" "+e.Action+"d"
	case "health_status unhealthy":
		ev.Severity, ev.Text = "warn", "Container "+name+" is unhealthy"
	case "health_status healthy":
		s.mu.Lock()
		was := s.health[key]
		s.mu.Unlock()
		if was != "unhealthy" {
			s.setHealth(key, "healthy")
			return
		}
		ev.Severity, ev.Text = "ok", "Container "+name+" is healthy again"
	default:
		return
	}
	if strings.HasPrefix(e.Action, "health_status") {
		s.setHealth(key, strings.TrimPrefix(e.Action, "health_status "))
	}
	if ev.TS == 0 {
		ev.TS = time.Now().UnixMilli()
	}
	ev.ContainerID = s.st.ContainerIDByName(ctx, systemID, name)
	s.addEvent(ctx, ev)
}

func (s *Service) setHealth(key, h string) {
	s.mu.Lock()
	s.health[key] = h
	s.mu.Unlock()
}

func (s *Service) addEvent(ctx context.Context, e store.Event) {
	saved, err := s.st.AddEvent(ctx, e)
	if err != nil {
		s.log.Warn("store event", "err", err)
		return
	}
	s.live.Publish("", "event", saved)
}

// AddEvent stores and broadcasts an event (used by the API and demo).
func (s *Service) AddEvent(ctx context.Context, e store.Event) { s.addEvent(ctx, e) }

// addDetail adds a sample to the system's current minute and stores the
// previous minute once a sample of a new minute arrives. Counters and
// filesystem sizes keep their last value; everything else is averaged.
func (s *Service) addDetail(ctx context.Context, systemID string, ts int64, values map[string]float64) {
	bucket := ts / 60_000 * 60_000
	s.detailMu.Lock()
	acc := s.detail[systemID]
	var done *detailAcc
	switch {
	case acc == nil:
		acc = &detailAcc{bucket: bucket, sums: map[string]float64{}, counts: map[string]int{}}
		s.detail[systemID] = acc
	case bucket < acc.bucket:
		s.detailMu.Unlock()
		return // a late sample replayed after a reconnect: its minute is gone
	case bucket > acc.bucket:
		done = acc
		acc = &detailAcc{bucket: bucket, sums: map[string]float64{}, counts: map[string]int{}}
		s.detail[systemID] = acc
	}
	for k, v := range values {
		if lastValueKey(k) {
			acc.sums[k], acc.counts[k] = v, 1
			continue
		}
		acc.sums[k] += v
		acc.counts[k]++
	}
	s.detailMu.Unlock()
	if done == nil {
		return
	}
	out := make(map[string]float64, len(done.sums))
	for k, sum := range done.sums {
		out[k] = sum / float64(done.counts[k])
	}
	if err := s.st.SaveHostDetail(ctx, systemID, done.bucket, out); err != nil {
		s.log.Warn("store detail metrics", "system", systemID, "err", err)
	}
}

func lastValueKey(k string) bool {
	return strings.HasSuffix(k, "Total") || strings.HasPrefix(k, "fs|")
}
