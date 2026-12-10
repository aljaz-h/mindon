package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/aljaz-h/mindon/internal/hub/live"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// wsRequest is a message from the browser.
type wsRequest struct {
	Type        string `json:"type"`
	Topic       string `json:"topic"`
	Sub         string `json:"sub"`
	ContainerID int64  `json:"containerId"`
	Tail        int    `json:"tail"`
	Since       int64  `json:"since"`
}

// logChunk is a log chunk as the browser receives it. Dropped counts lines
// skipped because the browser could not keep up.
type logChunk struct {
	protocol.LogsChunk
	Dropped int `json:"dropped,omitempty"`
}

const maxStreamsPerTab = 8

// logStreams are the log tails one browser tab has open.
type logStreams struct {
	s   *Server
	sub *live.Sub

	mu      sync.Mutex
	cancels map[string]func()
	dropped map[string]int
}

func newLogStreams(s *Server, sub *live.Sub) *logStreams {
	return &logStreams{s: s, sub: sub, cancels: map[string]func(){}, dropped: map[string]int{}}
}

func (l *logStreams) open(ctx context.Context, req wsRequest) {
	if req.Sub == "" || len(req.Sub) > 64 {
		return
	}
	l.close(req.Sub)
	l.mu.Lock()
	n := len(l.cancels)
	l.mu.Unlock()
	if n >= maxStreamsPerTab {
		l.sub.SendWait("logs.chunk", logChunk{LogsChunk: protocol.LogsChunk{Sub: req.Sub, End: true, Error: "too many log streams open in this tab"}}, time.Second)
		return
	}
	tail := req.Tail
	if tail <= 0 || tail > 5000 {
		tail = 300
	}
	cancel, err := l.s.Logs.Live(ctx, req.ContainerID, tail, req.Since, func(c protocol.LogsChunk) { l.deliver(req.Sub, c) })
	if err != nil {
		l.sub.SendWait("logs.chunk", logChunk{LogsChunk: protocol.LogsChunk{Sub: req.Sub, End: true, Error: err.Error(), Lines: []protocol.LogLine{}}}, time.Second)
		return
	}
	l.mu.Lock()
	l.cancels[req.Sub] = cancel
	l.mu.Unlock()
}

// deliver runs on the agent's read loop, so it never blocks for long.
func (l *logStreams) deliver(sub string, c protocol.LogsChunk) {
	c.Sub = sub
	if c.Lines == nil {
		c.Lines = []protocol.LogLine{}
	}
	l.mu.Lock()
	msg := logChunk{LogsChunk: c, Dropped: l.dropped[sub]}
	if c.End {
		delete(l.cancels, sub)
	}
	l.mu.Unlock()
	if c.End {
		go l.sub.SendWait("logs.chunk", msg, 5*time.Second)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sub.Send("logs.chunk", msg) {
		delete(l.dropped, sub)
	} else {
		l.dropped[sub] += len(c.Lines)
	}
}

func (l *logStreams) close(sub string) {
	l.mu.Lock()
	cancel, ok := l.cancels[sub]
	delete(l.cancels, sub)
	delete(l.dropped, sub)
	l.mu.Unlock()
	if ok {
		cancel()
	}
}

func (l *logStreams) closeAll() {
	l.mu.Lock()
	cancels := l.cancels
	l.cancels = map[string]func(){}
	l.mu.Unlock()
	for _, c := range cancels {
		c()
	}
}

// browserWS is the single multiplexed live-update socket of a browser tab.
// The browser may send {"type":"join"|"leave","topic":"…"} to receive
// per-topic streams; global updates always arrive.
func (s *Server) browserWS(w http.ResponseWriter, r *http.Request) {
	// Accept verifies that the Origin matches the Host, so other sites cannot
	// open this socket with the user's cookie.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 10)

	sub := s.Live.Subscribe()
	defer s.Live.Unsubscribe(sub)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	streams := newLogStreams(s, sub)
	defer streams.closeAll()

	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg wsRequest
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "join":
				sub.Join(msg.Topic)
			case "leave":
				sub.Leave(msg.Topic)
			case "logs.subscribe":
				streams.open(ctx, msg)
			case "logs.unsubscribe":
				streams.close(msg.Sub)
			}
		}
	}()

	hello, _ := json.Marshal(map[string]any{"type": "hello", "payload": map[string]any{"ts": time.Now().UnixMilli()}})
	if err := conn.Write(ctx, websocket.MessageText, hello); err != nil {
		return
	}
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case data := <-sub.C:
			wctx, c := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(wctx, websocket.MessageText, data)
			c()
			if err != nil {
				return
			}
		case <-ping.C:
			pctx, c := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			c()
			if err != nil {
				return
			}
		}
	}
}
