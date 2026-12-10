package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/dockerapi"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// containerPrev holds the previous counters of one container.
type containerPrev struct {
	cpuTotal, sysTotal uint64
	rx, tx, br, bw     uint64
	at                 time.Time
}

type inspectEntry struct {
	data dockerapi.Inspect
	at   time.Time
}

const inspectTTL = 60 * time.Second

// imageEntry is what the hub needs to know about a local image. Image IDs
// are content hashes, so entries never go stale; unused ones are dropped.
type imageEntry struct {
	digests []string
	version string
}

// VersionLabel is the OCI annotation images use for their version.
const VersionLabel = "org.opencontainers.image.version"

func (c *Collector) collectContainers(ctx context.Context) (protocol.ContainerMetrics, error) {
	list, err := c.docker.Containers(ctx)
	if err != nil {
		return protocol.ContainerMetrics{}, fmt.Errorf("list containers: %w", err)
	}
	out := make([]protocol.ContainerStat, len(list))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, ct := range list {
		out[i] = baseStat(ct)
		wg.Add(1)
		go func(i int, ct dockerapi.Container) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c.enrich(ctx, &out[i], ct)
		}(i, ct)
	}
	wg.Wait()

	c.mu.Lock()
	live := make(map[string]bool, len(list))
	for _, ct := range list {
		live[ct.ID] = true
	}
	for id := range c.prev {
		if !live[id] {
			delete(c.prev, id)
		}
	}
	for id := range c.inspect {
		if !live[id] {
			delete(c.inspect, id)
		}
	}
	images := map[string]bool{}
	for _, s := range out {
		images[s.ImageID] = true
	}
	for id := range c.images {
		if !images[id] {
			delete(c.images, id)
		}
	}
	c.mu.Unlock()

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return protocol.ContainerMetrics{Containers: out}, nil
}

func baseStat(ct dockerapi.Container) protocol.ContainerStat {
	s := protocol.ContainerStat{
		DockerID: ct.ID, Name: ct.Name(), Image: ct.Image, State: ct.State, Status: ct.Status,
		Created: ct.Created, Labels: ct.Labels, Health: healthFromStatus(ct.Status),
	}
	seen := map[string]bool{}
	for _, p := range ct.Ports {
		if p.PublicPort == 0 {
			continue
		}
		k := fmt.Sprintf("%d:%d/%s", p.PublicPort, p.PrivatePort, p.Type)
		if !seen[k] {
			seen[k] = true
			s.Ports = append(s.Ports, k)
		}
	}
	return s
}

func healthFromStatus(status string) string {
	switch {
	case strings.Contains(status, "(healthy)"):
		return "healthy"
	case strings.Contains(status, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(status, "(health: starting)"):
		return "starting"
	}
	return ""
}

// enrich adds restart count (from a cached inspect) and resource usage.
func (c *Collector) enrich(ctx context.Context, s *protocol.ContainerStat, ct dockerapi.Container) {
	// ImageID is sent only with its digests, so the hub never mistakes a
	// failed lookup for a locally built image.
	if img, ok := c.imageCached(ctx, ct.ImageID); ok {
		s.ImageID, s.RepoDigests, s.ImageVersion = ct.ImageID, img.digests, img.version
	}
	if ins, ok := c.inspectCached(ctx, ct.ID); ok {
		s.ImageRef = ins.Config.Image
		s.RestartCount = ins.RestartCount
		s.StartedAt = ins.StartedAtUnix()
		if ins.State.Health != nil && s.Health == "" {
			s.Health = ins.State.Health.Status
		}
	}
	if ct.State != "running" {
		return
	}
	st, err := c.docker.Stats(ctx, ct.ID)
	if err != nil {
		return
	}
	now := time.Now()
	cur := containerPrev{cpuTotal: st.CPUStats.CPUUsage.TotalUsage, sysTotal: st.CPUStats.SystemCPUUsage, at: now}
	cur.rx, cur.tx = st.NetTotals()
	cur.br, cur.bw = st.BlkTotals()
	s.Mem = st.MemUsed()
	s.MemLimit = st.MemoryStats.Limit

	c.mu.Lock()
	prev, had := c.prev[ct.ID]
	c.prev[ct.ID] = cur
	c.mu.Unlock()
	if !had {
		return
	}
	cpus := st.CPUStats.OnlineCPUs
	if cpus == 0 {
		cpus = len(st.CPUStats.CPUUsage.PercpuUsage)
	}
	if cpus == 0 {
		cpus = 1
	}
	if cur.sysTotal > prev.sysTotal && cur.cpuTotal >= prev.cpuTotal {
		s.CPU = float64(cur.cpuTotal-prev.cpuTotal) / float64(cur.sysTotal-prev.sysTotal) * float64(cpus) * 100
	}
	secs := now.Sub(prev.at).Seconds()
	s.NetRx, s.NetTx = rate(prev.rx, cur.rx, secs), rate(prev.tx, cur.tx, secs)
	s.BlkRead, s.BlkWrite = rate(prev.br, cur.br, secs), rate(prev.bw, cur.bw, secs)
}

func (c *Collector) inspectCached(ctx context.Context, id string) (dockerapi.Inspect, bool) {
	c.mu.Lock()
	e, ok := c.inspect[id]
	c.mu.Unlock()
	if ok && time.Since(e.at) < inspectTTL {
		return e.data, true
	}
	ins, err := c.docker.Inspect(ctx, id)
	if err != nil {
		return e.data, ok
	}
	c.mu.Lock()
	c.inspect[id] = inspectEntry{data: ins, at: time.Now()}
	c.mu.Unlock()
	return ins, true
}

func (c *Collector) imageCached(ctx context.Context, id string) (imageEntry, bool) {
	if id == "" {
		return imageEntry{}, false
	}
	c.mu.Lock()
	e, ok := c.images[id]
	c.mu.Unlock()
	if ok {
		return e, true
	}
	info, err := c.docker.ImageInspect(ctx, id)
	if err != nil {
		return imageEntry{}, false
	}
	e = imageEntry{digests: info.RepoDigests, version: info.Config.Labels[VersionLabel]}
	c.mu.Lock()
	c.images[id] = e
	c.mu.Unlock()
	return e, true
}

func (c *Collector) forgetInspect(id string) {
	c.mu.Lock()
	delete(c.inspect, id)
	c.mu.Unlock()
}

// interestingActions are the container events forwarded to the hub.
var interestingActions = map[string]bool{
	"create": true, "start": true, "stop": true, "die": true, "kill": true, "oom": true,
	"restart": true, "pause": true, "unpause": true, "destroy": true, "rename": true, "update": true,
}

func toEvent(ev dockerapi.Event) (protocol.DockerEvent, bool) {
	action := ev.Action
	if strings.HasPrefix(action, "health_status") {
		action = strings.TrimSpace(strings.ReplaceAll(action, "health_status:", "health_status"))
	} else if !interestingActions[action] {
		return protocol.DockerEvent{}, false
	}
	a := ev.Actor.Attributes
	return protocol.DockerEvent{
		DockerID: ev.Actor.ID, Name: a["name"], Image: a["image"], Action: action,
		ExitCode: a["exitCode"], Time: ev.TimeNano / int64(time.Millisecond),
	}, true
}
