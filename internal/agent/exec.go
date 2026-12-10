package agent

import (
	"context"
	"errors"
	"io"

	"github.com/aljaz-h/mindon/internal/dockerapi"
	"github.com/aljaz-h/mindon/internal/protocol"
)

type execSession struct {
	id    string
	conn  *dockerapi.ExecConn
	input chan []byte // written by one goroutine so a stalled shell never blocks the hub connection
}

// shellCmd prefers bash and falls back to sh, which nearly every image has.
var shellCmd = []string{"/bin/sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"}

func (c *Controller) startExec(ctx context.Context, req protocol.ExecStart, reply Reply) {
	exit := func(code int, err error) {
		e := protocol.ExecExit{Session: req.Session, Code: code}
		if err != nil {
			e.Error = err.Error()
		}
		send(reply, protocol.TypeExecExit, e)
	}
	switch {
	case c.docker == nil:
		exit(-1, errors.New("no Docker socket on this host"))
		return
	case !c.allowActions:
		exit(-1, errors.New("shells are turned off on this agent (DISABLE_ACTIONS)"))
		return
	}
	id, err := c.docker.ExecCreate(ctx, req.DockerID, dockerapi.ExecConfig{Cmd: shellCmd, Env: []string{"TERM=xterm-256color"}, Tty: true})
	if err != nil {
		exit(-1, err)
		return
	}
	conn, err := c.docker.ExecStart(ctx, id, true)
	if err != nil {
		exit(-1, err)
		return
	}
	s := &execSession{id: id, conn: conn, input: make(chan []byte, 256)}
	go func() {
		for b := range s.input {
			if _, err := conn.Write(b); err != nil {
				return
			}
		}
	}()
	defer close(s.input)
	c.mu.Lock()
	c.execs[req.Session] = s
	c.mu.Unlock()
	if req.Cols > 0 && req.Rows > 0 {
		_ = c.docker.ExecResize(ctx, id, req.Cols, req.Rows)
	}

	buf := make([]byte, 32<<10)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			send(reply, protocol.TypeExecOutput, protocol.ExecData{Session: req.Session, Data: append([]byte(nil), buf[:n]...)})
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			break
		}
	}
	conn.Close()
	c.mu.Lock()
	delete(c.execs, req.Session)
	c.mu.Unlock()
	code, cerr := c.docker.ExecExitCode(context.WithoutCancel(ctx), id)
	if cerr != nil {
		code = -1
	}
	exit(code, nil)
}

func (c *Controller) session(id string) *execSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.execs[id]
}

func (c *Controller) execInput(req protocol.ExecData) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.execs[req.Session]; s != nil {
		select {
		case s.input <- req.Data:
		default: // shell is not reading; drop rather than stall
		}
	}
}

func (c *Controller) execResize(ctx context.Context, req protocol.ExecResize) {
	if s := c.session(req.Session); s != nil && req.Cols > 0 && req.Rows > 0 {
		_ = c.docker.ExecResize(ctx, s.id, req.Cols, req.Rows)
	}
}

func (c *Controller) execClose(session string) {
	if s := c.session(session); s != nil {
		s.conn.Close()
	}
}
