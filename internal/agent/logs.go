package agent

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/dockerapi"
	"github.com/aljaz-h/mindon/internal/protocol"
)

const (
	logFlushEvery = 100 * time.Millisecond
	logBatchLines = 500
	logBatchBytes = 256 << 10
	maxTail       = 5000
)

func (c *Controller) subscribeLogs(ctx context.Context, req protocol.LogsSubscribe, reply Reply) {
	if c.docker == nil {
		send(reply, protocol.TypeLogsChunk, protocol.LogsChunk{Sub: req.Sub, End: true, Error: "no Docker socket on this host"})
		return
	}
	sctx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	if old, ok := c.logs[req.Sub]; ok {
		old()
	}
	c.logs[req.Sub] = cancel
	c.mu.Unlock()
	go func() {
		defer c.unsubscribeLogs(req.Sub)
		err := c.streamLogs(sctx, req, reply)
		if sctx.Err() != nil {
			return // unsubscribed: the hub is not waiting for an end marker
		}
		end := protocol.LogsChunk{Sub: req.Sub, End: true, Lines: []protocol.LogLine{}}
		if err != nil {
			end.Error = err.Error()
		}
		send(reply, protocol.TypeLogsChunk, end)
	}()
}

func (c *Controller) unsubscribeLogs(sub string) {
	c.mu.Lock()
	if cancel, ok := c.logs[sub]; ok {
		cancel()
		delete(c.logs, sub)
	}
	c.mu.Unlock()
}

// streamLogs reads the container's log stream and sends it in batches: at
// most every 100ms, or sooner when a batch is full.
func (c *Controller) streamLogs(ctx context.Context, req protocol.LogsSubscribe, reply Reply) error {
	insp, err := c.docker.Inspect(ctx, req.DockerID)
	if err != nil {
		return err
	}
	opts := dockerapi.LogsOptions{Tail: min(max(req.Tail, 0), maxTail), Follow: req.Follow}
	if req.Since > 0 {
		opts.Since = time.UnixMilli(req.Since)
		opts.Tail = -1
	}
	body, err := c.docker.Logs(ctx, req.DockerID, opts)
	if err != nil {
		return err
	}
	defer body.Close()
	go func() { <-ctx.Done(); body.Close() }()

	lines := make(chan dockerapi.LogLine, 1024)
	readErr := make(chan error, 1)
	go func() {
		defer close(lines)
		rd := dockerapi.NewLogReader(body, insp.Config.Tty)
		for {
			ln, err := rd.Next()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr <- err
				}
				return
			}
			select {
			case lines <- ln:
			case <-ctx.Done():
				return
			}
		}
	}()

	batch := make([]protocol.LogLine, 0, 64)
	size := 0
	flush := func() {
		if len(batch) == 0 {
			return
		}
		send(reply, protocol.TypeLogsChunk, protocol.LogsChunk{Sub: req.Sub, Lines: batch})
		batch = make([]protocol.LogLine, 0, 64)
		size = 0
	}
	tick := time.NewTicker(logFlushEvery)
	defer tick.Stop()
	for {
		select {
		case ln, ok := <-lines:
			if !ok {
				flush()
				select {
				case err := <-readErr:
					return err
				default:
					return nil
				}
			}
			if req.Since > 0 && ln.Time.UnixMilli() < req.Since {
				continue
			}
			stream := "out"
			if ln.Stderr {
				stream = "err"
			}
			msg := StripANSI(ln.Text)
			out := protocol.LogLine{TS: ln.Time.UnixMilli(), Stream: stream, Msg: msg}
			if req.Colors {
				out.Color = colorsOnly(ln.Text)
			}
			batch = append(batch, out)
			size += len(msg) + len(out.Color) + 32
			if len(batch) >= logBatchLines || size >= logBatchBytes {
				flush()
			}
		case <-tick.C:
			flush()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// StripANSI removes terminal escape sequences (colours, cursor moves) so
// lines can be searched and shown as plain text.
func StripANSI(s string) string { return filterANSI(s, false) }

// colorsOnly keeps a line's colour and style codes and removes every other
// escape sequence. It returns "" for a line without colours.
func colorsOnly(s string) string {
	if !strings.Contains(s, "\x1b[") {
		return ""
	}
	if out := filterANSI(s, true); strings.IndexByte(out, 0x1b) >= 0 {
		return out
	}
	return ""
}

func filterANSI(s string, colors bool) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != 0x1b {
			b.WriteByte(s[i])
			continue
		}
		if i+1 >= len(s) {
			break
		}
		switch s[i+1] {
		case '[': // CSI: parameters then a final byte in @..~
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if colors && j < len(s) && s[j] == 'm' {
				b.WriteString(s[i : j+1])
			}
			i = j
		case ']': // OSC: until BEL or ESC \
			j := i + 2
			for j < len(s) && s[j] != 0x07 && !(s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\') {
				j++
			}
			if j < len(s) && s[j] == 0x1b {
				j++
			}
			i = j
		default:
			i++
		}
	}
	return b.String()
}
