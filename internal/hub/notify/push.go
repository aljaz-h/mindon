package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/aljaz-h/mindon/internal/hub/netguard"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Web push sends to phones and browsers through the browser maker's push
// service (Google, Mozilla, Apple, Microsoft). Messages are encrypted for the
// device, so that service sees who gets one and when, not what it says.

const vapidKV = "push_vapid"

// pushContact identifies the sender to push services, which ask for a URL or
// an address. It is the project's page: never the admin's address.
const pushContact = "https://github.com/aljaz-h/mindon"

type vapidKeys struct {
	Public  string `json:"public"`
	Private string `json:"private"`
}

// pushClient only reaches public addresses: any signed-in person can
// register an endpoint, and redirects are not followed.
func pushClient() *http.Client {
	return &http.Client{Timeout: 20 * time.Second,
		Transport:     &http.Transport{DialContext: netguard.PublicDialer().DialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// vapid returns the hub's push keys, making them on first use. If the stored
// ones can't be read (the hub's secret changed), devices registered with them
// are gone too and have to be turned on again.
func (n *Notifier) vapid(ctx context.Context) (vapidKeys, error) {
	n.pushMu.Lock()
	defer n.pushMu.Unlock()
	if n.keys.Private != "" {
		return n.keys, nil
	}
	var k vapidKeys
	sealed, err := n.st.GetKV(ctx, vapidKV)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return k, err
	}
	if err == nil {
		if b, err := n.box.Open(sealed); err == nil && json.Unmarshal(b, &k) == nil && k.Private != "" {
			n.keys = k
			return k, nil
		}
		n.log.Warn("push keys can't be read with this secret: making new ones; devices need to be turned on again")
		if err := n.st.ClearPushDevices(ctx); err != nil {
			return k, err
		}
	}
	if k.Private, k.Public, err = webpush.GenerateVAPIDKeys(); err != nil {
		return k, fmt.Errorf("make push keys: %w", err)
	}
	b, _ := json.Marshal(k)
	if sealed, err = n.box.Seal(b); err != nil {
		return k, err
	}
	if err := n.st.SetKV(ctx, vapidKV, sealed); err != nil {
		return k, err
	}
	n.keys = k
	return k, nil
}

// PushKey is the public key browsers subscribe with.
func (n *Notifier) PushKey(ctx context.Context) (string, error) {
	k, err := n.vapid(ctx)
	return k.Public, err
}

// ValidatePushDevice checks what a browser sent before it is stored.
func ValidatePushDevice(d store.PushDevice) error {
	u, err := url.Parse(d.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(d.Endpoint) > 2000 {
		return errors.New("invalid push endpoint")
	}
	if key, err := decodeKey(d.P256dh); err != nil || len(key) != 65 {
		return errors.New("invalid push key")
	}
	if secret, err := decodeKey(d.Auth); err != nil || len(secret) != 16 {
		return errors.New("invalid push secret")
	}
	return nil
}

func decodeKey(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// SendToDevice pushes one message to one device. A device the push service
// no longer knows is removed.
func (n *Notifier) SendToDevice(ctx context.Context, d store.PushDevice, m Message) error {
	k, err := n.vapid(ctx)
	if err != nil {
		return err
	}
	body := m.Body
	if r := []rune(body); len(r) > 600 { // push services cap messages at 4 KB
		body = string(r[:600]) + "…"
	}
	tag := ""
	if m.Incident > 0 {
		tag = fmt.Sprintf("incident-%d", m.Incident)
	}
	payload, err := json.Marshal(map[string]string{"title": m.emoji() + " " + m.Title, "body": body, "url": m.Link, "tag": tag})
	if err != nil {
		return err
	}
	urgency := webpush.UrgencyNormal
	if m.Kind == "down" {
		urgency = webpush.UrgencyHigh
	}
	res, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{Endpoint: d.Endpoint, Keys: webpush.Keys{Auth: d.Auth, P256dh: d.P256dh}},
		&webpush.Options{HTTPClient: n.pushHC, Subscriber: pushContact, TTL: int((24 * time.Hour).Seconds()), Urgency: urgency, VAPIDPublicKey: k.Public, VAPIDPrivateKey: k.Private})
	if err != nil {
		return redact(err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		_ = n.st.DeletePushDevice(context.WithoutCancel(ctx), d.ID, 0)
		return errors.New("this device turned notifications off, so it was removed")
	case res.StatusCode >= 300:
		// Any signed-in person can pick the endpoint: don't echo its answer.
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<12))
		return fmt.Errorf("push service answered HTTP %d", res.StatusCode)
	}
	return n.st.PushSent(context.WithoutCancel(ctx), d.ID)
}

// sendPush pushes to every device. It fails only when no device got the
// message, so a retry never repeats it on the ones that did.
func (n *Notifier) sendPush(ctx context.Context, m Message) error {
	devices, err := n.st.PushDevices(ctx, 0)
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		return errors.New("no devices yet: turn on push under Settings → Notifications on each phone or browser")
	}
	results := make(chan error, len(devices))
	slots := make(chan struct{}, 8)
	for _, d := range devices {
		go func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			err := n.SendToDevice(ctx, d, m)
			if err != nil {
				err = fmt.Errorf("%s: %w", d.Name, err)
				n.log.Warn("push failed", "device", d.Name, "err", err)
			}
			results <- err
		}()
	}
	var errs []error
	for range devices {
		if err := <-results; err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) == len(devices) {
		return errors.Join(errs...)
	}
	return nil
}
