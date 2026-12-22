package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

func base64Std(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// Notifier delivers messages to stored channels and logs every attempt.
type Notifier struct {
	st  *store.Store
	box *secretbox.Box
	hc  *http.Client
	log *slog.Logger
	wg  sync.WaitGroup
	// pushHC reaches push services; tests point it at a fake one.
	pushHC *http.Client
	pushMu sync.Mutex
	keys   vapidKeys
	// Backoff between attempts; tests shorten it.
	Backoff []time.Duration
	// OnSent is called after each attempt (tests, live updates).
	OnSent func(store.Notification)
}

// New creates a notifier.
func New(st *store.Store, box *secretbox.Box, log *slog.Logger) *Notifier {
	return &Notifier{st: st, box: box, log: log, pushHC: pushClient(), hc: &http.Client{Timeout: 20 * time.Second},
		Backoff: []time.Duration{5 * time.Second, 30 * time.Second}}
}

// Seal encrypts a channel config for storage.
func (n *Notifier) Seal(c Config) (string, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return n.box.Seal(b)
}

// Open decrypts a stored channel config.
func (n *Notifier) Open(ch store.Channel) (Config, error) {
	var c Config
	b, err := n.box.Open(ch.ConfigEnc)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// Test sends a test message synchronously and returns the error, if any.
func (n *Notifier) Test(ctx context.Context, typ string, c Config, link string) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return n.send(ctx, typ, c, Message{Kind: "test", Title: "Mindon test notification",
		Body: "If you can read this, Mindon can reach this channel.", Link: link, Time: time.Now()})
}

func (n *Notifier) send(ctx context.Context, typ string, c Config, m Message) error {
	if typ == "push" {
		return n.sendPush(ctx, m)
	}
	return Send(ctx, n.hc, typ, c, m)
}

// Dispatch sends m to each enabled channel in the background, retrying
// failures, and records each final result.
func (n *Notifier) Dispatch(ctx context.Context, channelIDs []int64, monitorID int64, m Message) {
	for _, id := range channelIDs {
		ch, err := n.st.Channel(ctx, id)
		if err != nil || !ch.Enabled {
			continue
		}
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			n.deliver(ctx, ch, monitorID, m)
		}()
	}
}

// DefaultChannels returns enabled channels marked as default.
func (n *Notifier) DefaultChannels(ctx context.Context) []int64 {
	list, err := n.st.Channels(ctx)
	if err != nil {
		return nil
	}
	var ids []int64
	for _, c := range list {
		if c.IsDefault && c.Enabled {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// Wait blocks until background deliveries finish (tests, shutdown).
func (n *Notifier) Wait() { n.wg.Wait() }

func (n *Notifier) deliver(ctx context.Context, ch store.Channel, monitorID int64, m Message) {
	cfg, err := n.Open(ch)
	for attempt := 0; err == nil; attempt++ {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = n.send(sctx, ch.Type, cfg, m)
		cancel()
		if err == nil || attempt >= len(n.Backoff) || ctx.Err() != nil {
			break
		}
		n.log.Warn("notification failed, retrying", "channel", ch.Name, "err", err)
		select {
		case <-time.After(n.Backoff[attempt]):
		case <-ctx.Done():
		}
	}
	rec := store.Notification{ChannelID: ch.ID, Channel: ch.Name, MonitorID: monitorID, IncidentID: m.Incident, Kind: m.Kind, Title: m.Title, OK: err == nil}
	if err != nil {
		rec.Error = err.Error()
		n.log.Warn("notification failed", "channel", ch.Name, "err", err)
	}
	if e := n.st.AddNotification(context.WithoutCancel(ctx), rec); e != nil {
		n.log.Warn("record notification", "err", fmt.Errorf("%w", e))
	}
	if n.OnSent != nil {
		n.OnSent(rec)
	}
}
