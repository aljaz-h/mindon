package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/aljaz-h/mindon/internal/protocol"
	"github.com/aljaz-h/mindon/internal/version"
)

// Client connects a remote agent to the hub.
type Client struct {
	HubURL   string // https://mindon.example.com
	Token    string // single-use enrollment token, only needed the first time
	KeyFile  string // where the permanent agent key is stored
	Insecure bool   // allow plain ws:// (http) hubs
	// DisableActions refuses container actions and shells from the hub.
	DisableActions bool
	// SelfUpdate, when set, lets the hub install newer releases.
	SelfUpdate *SelfUpdate
	Interval   time.Duration
	Collector  *Collector
	Log        *slog.Logger

	buf *buffer
}

// ErrRefused means the hub rejected the agent; retrying will not help until
// the configuration changes (it is still retried, slowly).
var ErrRefused = errors.New("refused by hub")

const (
	bufferAge   = 10 * time.Minute
	bufferSize  = 400 // ~10 minutes of host + container samples plus events
	maxBackoff  = 60 * time.Second
	pingEvery   = 15 * time.Second
	dialTimeout = 20 * time.Second
)

// ConnectURL turns the hub's base URL into the agent WebSocket URL and
// enforces TLS unless insecure is set.
func ConnectURL(hub string, insecure bool) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(hub), "/"))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid hub URL %q", hub)
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		if !insecure {
			return "", fmt.Errorf("refusing to connect to %s without TLS: use an https:// hub URL or pass --insecure", u.Host)
		}
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("unsupported hub URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/agent/connect"
	return u.String(), nil
}

// Run keeps the agent connected until ctx is cancelled.
func (c *Client) Run(ctx context.Context) error {
	wsURL, err := ConnectURL(c.HubURL, c.Insecure)
	if err != nil {
		return err
	}
	if c.Interval == 0 {
		c.Interval = DefaultInterval
	}
	c.buf = newBuffer(bufferSize)
	go c.Collector.Run(ctx, c.Interval, c.buf.push)

	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := c.session(ctx, wsURL)
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(start) > 2*time.Minute {
			backoff = time.Second // the connection was healthy for a while
		}
		wait := backoff/2 + rand.N(backoff/2+1) // jitter so agents do not reconnect in lockstep
		c.Log.Warn("disconnected from hub", "err", err, "retry_in", wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		backoff = min(backoff*2, maxBackoff)
	}
	return nil
}

func (c *Client) credential() (string, error) {
	if b, err := os.ReadFile(c.KeyFile); err == nil {
		if k := strings.TrimSpace(string(b)); k != "" {
			return k, nil
		}
	}
	if c.Token == "" {
		return "", fmt.Errorf("no agent key at %s and no enrollment TOKEN given", c.KeyFile)
	}
	return c.Token, nil
}

func (c *Client) session(ctx context.Context, wsURL string) error {
	cred, err := c.credential()
	if err != nil {
		return err
	}
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	conn, resp, err := websocket.Dial(dctx, wsURL, &websocket.DialOptions{
		HTTPHeader:      http.Header{"Authorization": {"Bearer " + cred}, "User-Agent": {"mindon-agent/" + version.Version}},
		CompressionMode: websocket.CompressionContextTakeover,
	})
	cancel()
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("%w: credential not accepted (revoked key or used/expired token)", ErrRefused)
		}
		return fmt.Errorf("dial %s: %w", wsURL, err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	info := c.Collector.SystemInfo(ctx)
	ctrl := c.Collector.Controller(!c.DisableActions)
	if c.SelfUpdate != nil {
		ctrl.EnableSelfUpdate(c.SelfUpdate)
	}
	defer ctrl.StopAll()
	hello := protocol.Hello{AgentVersion: version.Version, ProtocolMajor: version.ProtocolMajor, Features: ctrl.Features(), SystemInfo: info}
	if err := writeEnv(ctx, conn, protocol.TypeHello, hello); err != nil {
		return err
	}
	welcome, err := readWelcome(ctx, conn)
	if err != nil {
		return err
	}
	if welcome.Key != "" {
		if err := saveKey(c.KeyFile, welcome.Key); err != nil {
			return fmt.Errorf("save agent key: %w", err)
		}
		c.Log.Info("enrolled with hub; key saved", "file", c.KeyFile)
	}
	c.Log.Info("connected to hub", "system", welcome.SystemID, "hub_version", welcome.HubVersion)

	sctx, stop := context.WithCancel(ctx)
	defer stop()
	readErr := make(chan error, 1)
	reply := func(env protocol.Envelope) {
		if err := writeRaw(sctx, conn, env); err != nil && sctx.Err() == nil {
			c.Log.Debug("reply to hub failed", "type", env.Type, "err", err)
		}
	}
	go func() { readErr <- readLoop(sctx, conn, func(env protocol.Envelope) { ctrl.Handle(sctx, env, reply) }) }()
	go func() {
		t := time.NewTicker(pingEvery)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
				pctx, cancel := context.WithTimeout(sctx, 10*time.Second)
				err := conn.Ping(pctx)
				cancel()
				if err != nil {
					stop()
					return
				}
			}
		}
	}()

	for {
		items := c.buf.drain()
		for i, env := range items {
			if time.Since(time.UnixMilli(env.TS)) > bufferAge {
				continue
			}
			if err := writeRaw(sctx, conn, env); err != nil {
				c.buf.unshift(items[i:]...)
				return err
			}
		}
		select {
		case <-sctx.Done():
			return errors.New("connection closed")
		case err := <-readErr:
			return err
		case <-c.buf.notify:
		}
	}
}

// readLoop handles messages from the hub: refusals end the session,
// everything else goes to the controller.
func readLoop(ctx context.Context, conn *websocket.Conn, handle func(protocol.Envelope)) error {
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env protocol.Envelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		if env.Type == protocol.TypeRefused {
			var r protocol.Refused
			_ = env.Decode(&r)
			return fmt.Errorf("%w: %s", ErrRefused, r.Reason)
		}
		handle(env)
	}
}

func readWelcome(ctx context.Context, conn *websocket.Conn) (protocol.Welcome, error) {
	var w protocol.Welcome
	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, data, err := conn.Read(rctx)
	if err != nil {
		return w, fmt.Errorf("waiting for welcome: %w", err)
	}
	var env protocol.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return w, err
	}
	if env.Type == protocol.TypeRefused {
		var r protocol.Refused
		_ = env.Decode(&r)
		return w, fmt.Errorf("%w: %s", ErrRefused, r.Reason)
	}
	if env.Type != protocol.TypeWelcome {
		return w, fmt.Errorf("unexpected %q before welcome", env.Type)
	}
	return w, env.Decode(&w)
}

func saveKey(path, key string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(key+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeEnv(ctx context.Context, conn *websocket.Conn, typ string, payload any) error {
	env, err := protocol.New(typ, payload)
	if err != nil {
		return err
	}
	return writeRaw(ctx, conn, env)
}

func writeRaw(ctx context.Context, conn *websocket.Conn, env protocol.Envelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, data)
}

// buffer queues messages while the hub is unreachable, dropping the oldest
// when full.
type buffer struct {
	mu     sync.Mutex
	items  []protocol.Envelope
	max    int
	notify chan struct{}
}

func newBuffer(max int) *buffer {
	return &buffer{max: max, notify: make(chan struct{}, 1)}
}

func (b *buffer) push(e protocol.Envelope) {
	b.mu.Lock()
	b.items = append(b.items, e)
	if over := len(b.items) - b.max; over > 0 {
		b.items = append([]protocol.Envelope(nil), b.items[over:]...)
	}
	b.mu.Unlock()
	select {
	case b.notify <- struct{}{}:
	default:
	}
}

func (b *buffer) drain() []protocol.Envelope {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.items
	b.items = nil
	return out
}

// unshift puts back messages that could not be sent, ahead of newer ones.
func (b *buffer) unshift(es ...protocol.Envelope) {
	b.mu.Lock()
	b.items = append(append([]protocol.Envelope(nil), es...), b.items...)
	if over := len(b.items) - b.max; over > 0 {
		b.items = b.items[over:]
	}
	b.mu.Unlock()
}

func (b *buffer) len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.items)
}
