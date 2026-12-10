package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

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

	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg struct {
				Type  string `json:"type"`
				Topic string `json:"topic"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "join":
				sub.Join(msg.Topic)
			case "leave":
				sub.Leave(msg.Topic)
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
