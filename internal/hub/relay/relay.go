// Package relay sends requests to agents (log streams, container actions,
// shells) and routes their answers back to whoever asked. Remote agents,
// the hub's built-in agent and the demo all plug in as a Link.
package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/protocol"
)

// Link delivers a message to one system's agent.
type Link interface {
	Send(ctx context.Context, env protocol.Envelope) error
}

// ErrOffline means the system's agent is not connected.
var ErrOffline = errors.New("the agent is not connected")

// Relay tracks links and in-flight requests.
type Relay struct {
	mu      sync.Mutex
	links   map[string]Link
	streams map[string]*stream
	pending map[string]chan protocol.ActionResult
	execs   map[string]*Exec
	watch   []func(systemID string, up bool)
}

type stream struct {
	systemID string
	fn       func(protocol.LogsChunk)
}

// New creates an empty relay.
func New() *Relay {
	return &Relay{links: map[string]Link{}, streams: map[string]*stream{},
		pending: map[string]chan protocol.ActionResult{}, execs: map[string]*Exec{}}
}

// OnLink registers a callback for links going up or down. Call it before
// any link attaches.
func (r *Relay) OnLink(fn func(systemID string, up bool)) {
	r.mu.Lock()
	r.watch = append(r.watch, fn)
	r.mu.Unlock()
}

// Attach makes a system reachable, replacing any older link.
func (r *Relay) Attach(systemID string, l Link) {
	r.mu.Lock()
	_, had := r.links[systemID]
	r.links[systemID] = l
	watch := r.watch
	r.mu.Unlock()
	if had {
		r.endAll(systemID, "the agent reconnected")
	}
	for _, fn := range watch {
		fn(systemID, true)
	}
}

// Detach removes a link if it is still the current one, ending every stream
// and shell that went through it.
func (r *Relay) Detach(systemID string, l Link) {
	r.mu.Lock()
	if cur, ok := r.links[systemID]; !ok || cur != l {
		r.mu.Unlock()
		return
	}
	delete(r.links, systemID)
	watch := r.watch
	r.mu.Unlock()
	r.endAll(systemID, ErrOffline.Error())
	for _, fn := range watch {
		fn(systemID, false)
	}
}

// Online reports whether a system has a link.
func (r *Relay) Online(systemID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.links[systemID]
	return ok
}

func (r *Relay) endAll(systemID, reason string) {
	r.mu.Lock()
	var ended []*stream
	var subs []string
	for id, s := range r.streams {
		if s.systemID == systemID {
			ended = append(ended, s)
			subs = append(subs, id)
			delete(r.streams, id)
		}
	}
	var execs []*Exec
	for id, e := range r.execs {
		if e.systemID == systemID {
			execs = append(execs, e)
			delete(r.execs, id)
		}
	}
	r.mu.Unlock()
	for i, s := range ended {
		s.fn(protocol.LogsChunk{Sub: subs[i], End: true, Error: reason})
	}
	for _, e := range execs {
		e.finish(-1, reason)
	}
}

func (r *Relay) send(ctx context.Context, systemID, typ string, payload any) error {
	r.mu.Lock()
	l, ok := r.links[systemID]
	r.mu.Unlock()
	if !ok {
		return ErrOffline
	}
	env, err := protocol.New(typ, payload)
	if err != nil {
		return err
	}
	return l.Send(ctx, env)
}

// Handle routes an agent's answer. It returns false for messages that are
// not answers (metrics, events), which the caller handles itself.
func (r *Relay) Handle(systemID string, env protocol.Envelope) bool {
	switch env.Type {
	case protocol.TypeLogsChunk:
		var c protocol.LogsChunk
		if env.Decode(&c) != nil {
			return true
		}
		r.mu.Lock()
		s, ok := r.streams[c.Sub]
		if ok && s.systemID != systemID {
			ok = false // an agent may only answer its own streams
		}
		if ok && c.End {
			delete(r.streams, c.Sub)
		}
		r.mu.Unlock()
		if ok {
			s.fn(c)
		}
	case protocol.TypeActionResult:
		var res protocol.ActionResult
		if env.Decode(&res) != nil {
			return true
		}
		r.mu.Lock()
		ch, ok := r.pending[systemID+"/"+res.ID]
		delete(r.pending, systemID+"/"+res.ID)
		r.mu.Unlock()
		if ok {
			ch <- res
		}
	case protocol.TypeExecOutput:
		var d protocol.ExecData
		if env.Decode(&d) == nil {
			if e := r.exec(systemID, d.Session); e != nil {
				e.output(d.Data)
			}
		}
	case protocol.TypeExecExit:
		var x protocol.ExecExit
		if env.Decode(&x) == nil {
			if e := r.exec(systemID, x.Session); e != nil {
				r.mu.Lock()
				delete(r.execs, x.Session)
				r.mu.Unlock()
				e.finish(x.Code, x.Error)
			}
		}
	default:
		return false
	}
	return true
}

// Subscribe starts a log stream. fn receives every chunk, including a final
// one with End set, and must not block. The returned cancel stops the stream.
func (r *Relay) Subscribe(ctx context.Context, systemID string, req protocol.LogsSubscribe, fn func(protocol.LogsChunk)) (cancel func(), err error) {
	req.Sub = newID()
	r.mu.Lock()
	r.streams[req.Sub] = &stream{systemID: systemID, fn: fn}
	r.mu.Unlock()
	if err := r.send(ctx, systemID, protocol.TypeLogsSubscribe, req); err != nil {
		r.mu.Lock()
		delete(r.streams, req.Sub)
		r.mu.Unlock()
		return nil, err
	}
	return func() {
		r.mu.Lock()
		_, live := r.streams[req.Sub]
		delete(r.streams, req.Sub)
		r.mu.Unlock()
		if live {
			_ = r.send(context.Background(), systemID, protocol.TypeLogsUnsubscribe, protocol.LogsUnsubscribe{Sub: req.Sub})
		}
	}, nil
}

// Run performs a container action and waits for the agent's answer.
func (r *Relay) Run(ctx context.Context, systemID string, req protocol.ActionRun, timeout time.Duration) (protocol.ActionResult, error) {
	req.ID = newID()
	return r.request(ctx, systemID, protocol.TypeActionRun, req.ID, req, timeout)
}

// Update asks an agent to replace itself and waits for its answer, which
// comes just before it restarts.
func (r *Relay) Update(ctx context.Context, systemID string, req protocol.AgentUpdate, timeout time.Duration) (protocol.ActionResult, error) {
	req.ID = newID()
	return r.request(ctx, systemID, protocol.TypeAgentUpdate, req.ID, req, timeout)
}

// request sends a message whose answer is an ActionResult with the same id.
func (r *Relay) request(ctx context.Context, systemID, typ, id string, payload any, timeout time.Duration) (protocol.ActionResult, error) {
	ch := make(chan protocol.ActionResult, 1)
	key := systemID + "/" + id
	r.mu.Lock()
	r.pending[key] = ch
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.pending, key)
		r.mu.Unlock()
	}()
	if err := r.send(ctx, systemID, typ, payload); err != nil {
		return protocol.ActionResult{}, err
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case res := <-ch:
		return res, nil
	case <-t.C:
		return protocol.ActionResult{}, errors.New("the agent did not answer in time")
	case <-ctx.Done():
		return protocol.ActionResult{}, ctx.Err()
	}
}

func (r *Relay) exec(systemID, session string) *Exec {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.execs[session]; ok && e.systemID == systemID {
		return e
	}
	return nil
}

func newID() string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
