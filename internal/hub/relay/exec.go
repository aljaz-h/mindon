package relay

import (
	"context"
	"sync"

	"github.com/aljaz-h/mindon/internal/protocol"
)

// Exec is an interactive shell running in a container.
type Exec struct {
	r        *Relay
	systemID string
	session  string
	onOutput func([]byte)
	onExit   func(code int, reason string)
	once     sync.Once
}

// StartExec opens a shell. onOutput and onExit are called from the agent's
// read loop and must not block for long.
func (r *Relay) StartExec(ctx context.Context, systemID, dockerID string, cols, rows int, onOutput func([]byte), onExit func(int, string)) (*Exec, error) {
	e := &Exec{r: r, systemID: systemID, session: newID(), onOutput: onOutput, onExit: onExit}
	r.mu.Lock()
	r.execs[e.session] = e
	r.mu.Unlock()
	err := r.send(ctx, systemID, protocol.TypeExecStart, protocol.ExecStart{Session: e.session, DockerID: dockerID, Cols: cols, Rows: rows})
	if err != nil {
		r.mu.Lock()
		delete(r.execs, e.session)
		r.mu.Unlock()
		return nil, err
	}
	return e, nil
}

// Input sends keystrokes.
func (e *Exec) Input(ctx context.Context, data []byte) error {
	return e.r.send(ctx, e.systemID, protocol.TypeExecInput, protocol.ExecData{Session: e.session, Data: data})
}

// Resize changes the terminal size.
func (e *Exec) Resize(ctx context.Context, cols, rows int) error {
	return e.r.send(ctx, e.systemID, protocol.TypeExecResize, protocol.ExecResize{Session: e.session, Cols: cols, Rows: rows})
}

// Close ends the shell.
func (e *Exec) Close() {
	_ = e.r.send(context.Background(), e.systemID, protocol.TypeExecClose, protocol.ExecClose{Session: e.session})
}

func (e *Exec) output(b []byte) { e.onOutput(b) }

func (e *Exec) finish(code int, reason string) {
	e.once.Do(func() { e.onExit(code, reason) })
}
