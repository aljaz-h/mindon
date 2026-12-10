package agent

import (
	"context"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/aljaz-h/mindon/internal/dockerapi"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// Reply sends a message back to the hub. It must be safe for concurrent use.
type Reply = Emit

// Controller answers the hub's requests: log streams, container actions and
// shells. One controller serves one hub connection at a time; StopAll ends
// everything it started when that connection goes away.
type Controller struct {
	docker       *dockerapi.Client
	log          *slog.Logger
	allowActions bool
	selfID       string
	update       *SelfUpdate

	mu    sync.Mutex
	logs  map[string]context.CancelFunc
	execs map[string]*execSession
}

// NewController creates a controller. docker may be nil (no Docker socket).
// allowActions=false refuses container actions and shells whatever the hub
// asks, for agents whose owners want read-only monitoring.
func NewController(docker *dockerapi.Client, log *slog.Logger, allowActions bool) *Controller {
	return &Controller{docker: docker, log: log, allowActions: allowActions, selfID: selfContainerID(),
		logs: map[string]context.CancelFunc{}, execs: map[string]*execSession{}}
}

// Controller returns a controller sharing the collector's Docker client.
func (c *Collector) Controller(allowActions bool) *Controller {
	return NewController(c.docker, c.log, allowActions)
}

// Features lists what this agent can do, for the hub's UI.
func (c *Controller) Features() []string {
	var f []string
	if c.update != nil {
		f = append(f, protocol.FeatureUpdate)
	}
	if c.docker == nil {
		return f
	}
	f = append(f, protocol.FeatureLogs)
	if c.allowActions {
		f = append(f, protocol.FeatureActions, protocol.FeatureExec)
	}
	return f
}

// Handle processes one request. Long-running work happens in goroutines, so
// Handle returns quickly and can be called from a read loop.
func (c *Controller) Handle(ctx context.Context, env protocol.Envelope, reply Reply) {
	switch env.Type {
	case protocol.TypeLogsSubscribe:
		var req protocol.LogsSubscribe
		if env.Decode(&req) == nil {
			c.subscribeLogs(ctx, req, reply)
		}
	case protocol.TypeLogsUnsubscribe:
		var req protocol.LogsUnsubscribe
		if env.Decode(&req) == nil {
			c.unsubscribeLogs(req.Sub)
		}
	case protocol.TypeAgentUpdate:
		var req protocol.AgentUpdate
		if env.Decode(&req) == nil {
			go c.selfUpdate(ctx, req, reply)
		}
	case protocol.TypeActionRun:
		var req protocol.ActionRun
		if env.Decode(&req) == nil {
			go func() { send(reply, protocol.TypeActionResult, c.runAction(ctx, req)) }()
		}
	case protocol.TypeExecStart:
		var req protocol.ExecStart
		if env.Decode(&req) == nil {
			go c.startExec(ctx, req, reply)
		}
	case protocol.TypeExecInput:
		var req protocol.ExecData
		if env.Decode(&req) == nil {
			c.execInput(req)
		}
	case protocol.TypeExecResize:
		var req protocol.ExecResize
		if env.Decode(&req) == nil {
			c.execResize(ctx, req)
		}
	case protocol.TypeExecClose:
		var req protocol.ExecClose
		if env.Decode(&req) == nil {
			c.execClose(req.Session)
		}
	}
}

// StopAll cancels every stream and shell.
func (c *Controller) StopAll() {
	c.mu.Lock()
	for id, cancel := range c.logs {
		cancel()
		delete(c.logs, id)
	}
	execs := c.execs
	c.execs = map[string]*execSession{}
	c.mu.Unlock()
	for _, e := range execs {
		e.conn.Close()
	}
}

// isSelf reports whether dockerID is the container this process runs in.
func (c *Controller) isSelf(dockerID string) bool {
	return c.selfID != "" && (strings.HasPrefix(dockerID, c.selfID) || strings.HasPrefix(c.selfID, dockerID))
}

var (
	containerIDInMount = regexp.MustCompile(`/containers/([0-9a-f]{64})/`)
	shortID            = regexp.MustCompile(`^[0-9a-f]{12}$`)
)

// selfContainerID finds the Docker id of the container we run in, if any.
func selfContainerID() string {
	if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if m := containerIDInMount.FindSubmatch(b); m != nil {
			return string(m[1])
		}
	}
	if h, err := os.Hostname(); err == nil && shortID.MatchString(h) {
		return h
	}
	return ""
}
