// Package gateway accepts WebSocket connections from remote agents.
// Agents always dial out to the hub, so no port is opened on agent machines.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/aljaz-h/mindon/internal/hub/auth"
	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/relay"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
	"github.com/aljaz-h/mindon/internal/version"
)

// Token prefixes tell enrollment tokens and permanent agent keys apart.
const (
	EnrollPrefix = "mdn_"
	KeyPrefix    = "mdk_"
)

const (
	helloTimeout = 15 * time.Second
	readTimeout  = 60 * time.Second // agents send metrics every 10s and ping every 15s
	pingEvery    = 15 * time.Second
	maxMessage   = 8 << 20
)

// Gateway tracks connected agents.
type Gateway struct {
	st     *store.Store
	ingest *ingest.Service
	relay  *relay.Relay
	log    *slog.Logger

	mu    sync.Mutex
	conns map[string]*agentConn
}

type agentConn struct {
	conn   *websocket.Conn
	cancel context.CancelFunc
}

// Send implements relay.Link.
func (c *agentConn) Send(ctx context.Context, env protocol.Envelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.conn.Write(wctx, websocket.MessageText, data)
}

// New creates a gateway.
func New(st *store.Store, in *ingest.Service, rl *relay.Relay, log *slog.Logger) *Gateway {
	return &Gateway{st: st, ingest: in, relay: rl, log: log, conns: map[string]*agentConn{}}
}

// Connected reports whether a system's agent is connected right now.
func (g *Gateway) Connected(systemID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.conns[systemID]
	return ok
}

// Disconnect closes a system's agent connection, e.g. after revoking it.
func (g *Gateway) Disconnect(systemID string) {
	g.mu.Lock()
	c, ok := g.conns[systemID]
	g.mu.Unlock()
	if ok {
		c.cancel()
		_ = c.conn.Close(websocket.StatusPolicyViolation, "revoked")
	}
}

// ServeHTTP authenticates an agent, upgrades the connection and streams its
// messages into the ingest pipeline.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if !strings.HasPrefix(token, EnrollPrefix) && !strings.HasPrefix(token, KeyPrefix) {
		http.Error(w, "missing agent token", http.StatusUnauthorized)
		return
	}
	// Check the token before upgrading so bad tokens cost nothing.
	var systemID string
	if strings.HasPrefix(token, KeyPrefix) {
		id, err := g.st.SystemByKey(r.Context(), auth.HashToken(token))
		if err != nil {
			http.Error(w, "unknown agent key", http.StatusUnauthorized)
			return
		}
		systemID = id
	} else if !g.enrollmentValid(r.Context(), token) {
		http.Error(w, "invalid or expired enrollment token", http.StatusUnauthorized)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxMessage)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hello, err := readHello(ctx, conn)
	if err != nil {
		g.refuse(ctx, conn, err.Error())
		return
	}
	if d := hello.ProtocolMajor - version.ProtocolMajor; d > 1 || d < -1 {
		g.refuse(ctx, conn, fmt.Sprintf("agent protocol v%d is not compatible with hub protocol v%d: update the agent", hello.ProtocolMajor, version.ProtocolMajor))
		return
	}

	welcome := protocol.Welcome{HubVersion: version.Version}
	if systemID == "" {
		key := auth.NewToken(KeyPrefix)
		id, err := g.st.RedeemEnrollment(ctx, auth.HashToken(token), auth.HashToken(key))
		if err != nil {
			g.refuse(ctx, conn, "enrollment token already used or expired")
			return
		}
		systemID, welcome.Key = id, key
	}
	welcome.SystemID = systemID
	if err := send(ctx, conn, protocol.TypeWelcome, welcome); err != nil {
		return
	}

	ac := &agentConn{conn: conn, cancel: cancel}
	g.register(systemID, ac)
	defer g.unregister(systemID, conn)
	if err := g.ingest.Hello(ctx, systemID, hello); err != nil {
		g.log.Warn("agent hello", "system", systemID, "err", err)
	}
	g.relay.Attach(systemID, ac)
	defer g.relay.Detach(systemID, ac)
	g.log.Info("agent connected", "system", systemID, "host", hello.Hostname, "version", hello.AgentVersion)

	go g.pinger(ctx, conn)
	g.readLoop(ctx, conn, systemID)

	// Only mark offline if no newer connection replaced this one.
	if g.current(systemID) == conn {
		g.ingest.Disconnected(context.Background(), systemID)
	}
	g.log.Info("agent disconnected", "system", systemID)
}

func (g *Gateway) enrollmentValid(ctx context.Context, token string) bool {
	var n int
	err := g.st.R.QueryRowContext(ctx, `SELECT count(*) FROM enrollment_tokens WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		auth.HashToken(token), time.Now().UnixMilli()).Scan(&n)
	return err == nil && n > 0
}

func (g *Gateway) readLoop(ctx context.Context, conn *websocket.Conn, systemID string) {
	for {
		rctx, cancel := context.WithTimeout(ctx, readTimeout)
		_, data, err := conn.Read(rctx)
		cancel()
		if err != nil {
			return
		}
		var env protocol.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			g.log.Warn("bad agent message", "system", systemID, "err", err)
			continue
		}
		if g.relay.Handle(systemID, env) {
			continue
		}
		if err := g.ingest.Handle(ctx, systemID, env); err != nil {
			g.log.Warn("ingest", "system", systemID, "type", env.Type, "err", err)
		}
	}
}

func (g *Gateway) pinger(ctx context.Context, conn *websocket.Conn) {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				_ = conn.Close(websocket.StatusGoingAway, "ping timeout")
				return
			}
		}
	}
}

func (g *Gateway) register(id string, c *agentConn) {
	g.mu.Lock()
	old, ok := g.conns[id]
	g.conns[id] = c
	g.mu.Unlock()
	if ok { // the same agent reconnected before we noticed the old socket died
		old.cancel()
		_ = old.conn.Close(websocket.StatusPolicyViolation, "replaced by a newer connection")
	}
}

func (g *Gateway) unregister(id string, conn *websocket.Conn) {
	g.mu.Lock()
	if c, ok := g.conns[id]; ok && c.conn == conn {
		delete(g.conns, id)
	}
	g.mu.Unlock()
	_ = conn.CloseNow()
}

func (g *Gateway) current(id string) *websocket.Conn {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c, ok := g.conns[id]; ok {
		return c.conn
	}
	return nil
}

func (g *Gateway) refuse(ctx context.Context, conn *websocket.Conn, reason string) {
	g.log.Warn("agent refused", "reason", reason)
	_ = send(ctx, conn, protocol.TypeRefused, protocol.Refused{Reason: reason})
	_ = conn.Close(websocket.StatusPolicyViolation, truncate(reason, 120))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func readHello(ctx context.Context, conn *websocket.Conn) (protocol.Hello, error) {
	var h protocol.Hello
	rctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	_, data, err := conn.Read(rctx)
	if err != nil {
		return h, fmt.Errorf("no hello: %w", err)
	}
	var env protocol.Envelope
	if err := json.Unmarshal(data, &env); err != nil || env.Type != protocol.TypeHello {
		return h, errors.New("first message must be hello")
	}
	return h, env.Decode(&h)
}

func send(ctx context.Context, conn *websocket.Conn, typ string, payload any) error {
	env, err := protocol.New(typ, payload)
	if err != nil {
		return err
	}
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, data)
}
