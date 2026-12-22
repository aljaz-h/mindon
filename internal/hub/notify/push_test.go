package notify

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/netguard"
	"github.com/aljaz-h/mindon/internal/hub/secretbox"
	"github.com/aljaz-h/mindon/internal/hub/store"
)

func pushNotifier(t *testing.T) (*Notifier, *store.Store, int64) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	u, err := st.CreateFirstAdmin(ctx, "al", "", "Al", "hash")
	if err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.New([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	return New(st, box, slog.New(slog.NewTextHandler(io.Discard, nil))), st, u.ID
}

func device(t *testing.T, user int64, endpoint string) store.PushDevice {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return store.PushDevice{UserID: user, Name: "Phone", Endpoint: endpoint,
		P256dh: base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 16))}
}

func TestPushReachesDevicesAndForgetsGoneOnes(t *testing.T) {
	n, st, uid := pushNotifier(t)
	ctx := context.Background()
	msg := Message{Kind: "down", Title: "api is down", Body: "secret detail", Time: time.Now()}
	if err := n.send(ctx, "push", Config{}, msg); err == nil {
		t.Fatal("push without devices must say so")
	}
	var got atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			w.WriteHeader(http.StatusGone)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "secret detail") {
			t.Error("message sent in the clear")
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid ") || r.Header.Get("Urgency") != "high" || r.Header.Get("Content-Encoding") != "aes128gcm" {
			t.Errorf("headers: %v", r.Header)
		}
		got.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	n.pushHC = srv.Client()
	for _, p := range []string{"/ok", "/gone"} {
		if _, err := st.SavePushDevice(ctx, device(t, uid, srv.URL+p)); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.send(ctx, "push", Config{}, msg); err != nil {
		t.Fatal(err)
	}
	left, _ := st.PushDevices(ctx, 0)
	if got.Load() != 1 || len(left) != 1 || left[0].LastSentAt == 0 || !strings.HasSuffix(left[0].Endpoint, "/ok") {
		t.Fatalf("sent %d, left %+v", got.Load(), left)
	}
	// The keys survive a restart: devices stay valid.
	k1, _ := n.PushKey(ctx)
	k2, err := New(st, n.box, n.log).PushKey(ctx)
	if err != nil || k1 == "" || k1 != k2 {
		t.Fatalf("keys changed: %q %q %v", k1, k2, err)
	}
	// Signing in as someone else on the same browser moves it, not doubles it.
	if _, err := st.SavePushDevice(ctx, left[0]); err != nil {
		t.Fatal(err)
	}
	if left, _ = st.PushDevices(ctx, uid); len(left) != 1 {
		t.Fatalf("device doubled: %d", len(left))
	}
}

func TestPushNeverReachesTheHubsNetwork(t *testing.T) {
	n, _, uid := pushNotifier(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("reached a private address") }))
	defer srv.Close()
	if err := n.SendToDevice(context.Background(), device(t, uid, srv.URL), Message{Title: "x"}); !errors.Is(err, netguard.ErrPrivateAddress) {
		t.Fatalf("err = %v", err)
	}
	for _, e := range []string{"http://fcm.googleapis.com/x", "https://", "https://user:pw@example.com/x", "file:///etc/passwd"} {
		if ValidatePushDevice(device(t, uid, e)) == nil {
			t.Errorf("%s accepted", e)
		}
	}
	if err := ValidatePushDevice(device(t, uid, "https://fcm.googleapis.com/fcm/send/abc")); err != nil {
		t.Error(err)
	}
}

func TestServiceURLs(t *testing.T) {
	for _, u := range []string{
		"pushover://shoutrrr:azGDORePK8gMaC0QOYAMyEEuzJnyUi@uQiRzpo4DXghDmr9QzzfQu27cmVRsG",
		"matrix://user:password@matrix.example.com/?rooms=!room:example.com",
		"teams://?host=https://default0a1b2c3d4e5f.12.environment.api.powerplatform.com:443/powerautomate/automations/direct/workflows/0a1b2c3d4e5f60718293a4b5c6d7e8f9/triggers/manual/paths/invoke?api-version=1&sp=%2Ftriggers%2Fmanual%2Frun&sv=1.0&sig=abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		"mattermost://mattermost.example.com/bywsw8zt5jgpte3nm65qjiru6h",
		"rocketchat://chat.example.com/8eGdRzc9r4YYNyvge/2XYQcX9NBwJBKfQnphpebPcnXZcPEi32Nt4NKJfrnbhsbRfX",
		"zulip://bot%40zulip.example.com:correcthorse@zulip.example.com/?stream=alerts&topic=mindon",
		"googlechat://chat.googleapis.com/v1/spaces/FOO/messages?key=bar&token=baz",
		"signal://user:password@localhost:8080/+18005550100/+18005550101",
		"homeassistant://LONG_LIVED_TOKEN@ha.example.com",
		"opsgenie://api.opsgenie.com/eb243592-faa2-4ba2-a551q-1afdf565c889",
		"pagerduty:///0123456789abcdef0123456789abcdef",
		"bark://:devicekey@api.day.app",
		"twilio://AC" + strings.Repeat("0", 32) + ":" + strings.Repeat("0", 32) + "@+15551234567/+15557654321", // not a real account
		"pushbullet://o.0123456789abcdefghijABCDEFGHIJ12",
	} {
		if err := (Config{URL: u}).Validate("shoutrrr"); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"", "hello", "logger://", "nosuchservice://token-1234567"} {
		if err := (Config{URL: u}).Validate("shoutrrr"); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
}

func TestServiceDeliveryAndRedaction(t *testing.T) {
	var body string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	c := Config{URL: "mattermost://" + host + "/supersecrettoken123?disabletls=yes"}
	m := Message{Kind: "down", Title: "api is down", Body: "HTTP 500", Link: "https://hub/monitors/1", Time: time.Now()}
	if err := Send(context.Background(), srv.Client(), "shoutrrr", c, m); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"api is down", "HTTP 500", "https://hub/monitors/1"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q: %s", want, body)
		}
	}
	status = http.StatusForbidden
	err := Send(context.Background(), srv.Client(), "shoutrrr", c, m)
	if err == nil {
		t.Fatal("failure not reported")
	}
	srv.Close()
	err2 := Send(context.Background(), srv.Client(), "shoutrrr", c, m)
	for _, e := range []error{err, err2} {
		if e == nil || strings.Contains(e.Error(), "supersecrettoken123") {
			t.Errorf("error leaks the token or is missing: %v", e)
		}
	}
}
