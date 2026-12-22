// Package agent collects host and container metrics. It is shared by the
// stand-alone agent binary and the hub's built-in local agent.
package agent

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/dockerapi"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// DefaultInterval is how often metrics are sampled.
const DefaultInterval = 10 * time.Second

// Collector samples metrics from the machine it runs on.
type Collector struct {
	docker *dockerapi.Client // nil when no Docker socket is visible
	log    *slog.Logger

	host     hostState
	detail   detailState
	dockerDF dockerDiskCache
	gpu      gpuCache
	smart    diskHealthCache
	mu       sync.Mutex
	prev     map[string]containerPrev
	inspect  map[string]inspectEntry
	images   map[string]imageEntry
}

// NewCollector creates a collector. Docker metrics are enabled when a socket
// exists at dockerSocket.
func NewCollector(dockerSocket string, log *slog.Logger) *Collector {
	// Container images set HOST_PROC=/host/proc; if the user did not mount
	// it, fall back to our own /proc instead of failing every read.
	for _, k := range []string{"HOST_PROC", "HOST_SYS", "HOST_ROOT"} {
		if p := os.Getenv(k); p != "" {
			if _, err := os.Stat(p); err != nil {
				log.Warn("host path not mounted, using the container's own view", "env", k, "path", p)
				os.Unsetenv(k)
			}
		}
	}
	c := &Collector{log: log, prev: map[string]containerPrev{}, inspect: map[string]inspectEntry{}, images: map[string]imageEntry{}}
	if dockerSocket != "" && dockerapi.SocketAvailable(dockerSocket) {
		c.docker = dockerapi.New(dockerSocket)
	}
	return c
}

// HasDocker reports whether container metrics are available.
func (c *Collector) HasDocker() bool { return c.docker != nil }

// SystemInfo describes the machine.
func (c *Collector) SystemInfo(ctx context.Context) protocol.SystemInfo { return c.systemInfo(ctx) }

// Emit receives every message the collector produces.
type Emit func(protocol.Envelope)

// Run samples metrics every interval and streams Docker events until ctx ends.
func (c *Collector) Run(ctx context.Context, interval time.Duration, emit Emit) {
	if c.docker != nil {
		go c.watchEvents(ctx, emit)
	}
	// Prime the counters so the first real sample already has rates.
	c.sample(ctx, nil)
	t := time.NewTicker(interval)
	defer t.Stop()
	first := time.NewTimer(2 * time.Second)
	defer first.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
			c.sample(ctx, emit)
		case <-t.C:
			c.sample(ctx, emit)
		}
	}
}

func (c *Collector) sample(ctx context.Context, emit Emit) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	hm := c.collectHost(ctx)
	var cm protocol.ContainerMetrics
	var cerr error
	if c.docker != nil {
		cm, cerr = c.collectContainers(ctx)
		if cerr != nil {
			c.log.Warn("container metrics failed", "err", cerr)
		}
	}
	if emit == nil {
		return
	}
	send(emit, protocol.TypeMetricsHost, hm)
	if c.docker != nil && cerr == nil {
		send(emit, protocol.TypeMetricsContainers, cm)
	}
}

func send(emit Emit, typ string, payload any) {
	env, err := protocol.New(typ, payload)
	if err != nil {
		return
	}
	emit(env)
}

func (c *Collector) watchEvents(ctx context.Context, emit Emit) {
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := c.docker.Events(ctx, func(ev dockerapi.Event) {
			c.forgetInspect(ev.Actor.ID)
			if de, ok := toEvent(ev); ok {
				send(emit, protocol.TypeDockerEvent, de)
			}
		})
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		c.log.Debug("docker event stream ended, retrying", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}
