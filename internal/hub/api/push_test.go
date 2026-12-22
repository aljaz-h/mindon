package api

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"testing"
)

func TestPushDevices(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	code, out := h.do(t, "GET", "/api/push", nil)
	if key, _ := out["publicKey"].(string); code != http.StatusOK || len(key) != 87 || out["channel"] != false {
		t.Fatalf("status %d: %v", code, out)
	}
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	device := func(endpoint string) map[string]any {
		return map[string]any{"name": "Phone", "endpoint": endpoint, "keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(make([]byte, 16))}}
	}
	if code, _ := h.do(t, "POST", "/api/push/devices", device("http://push.example.com/x")); code != http.StatusBadRequest {
		t.Errorf("plain http endpoint: %d", code)
	}
	// An endpoint inside the hub's network is never called, and a device
	// the first message didn't reach isn't kept.
	if code, _ := h.do(t, "POST", "/api/push/devices", device("https://127.0.0.1:9/x")); code != http.StatusBadGateway {
		t.Errorf("private endpoint: %d", code)
	}
	if _, out := h.do(t, "GET", "/api/push", nil); len(out["devices"].([]any)) != 0 || out["channel"] != false {
		t.Errorf("unreachable device kept: %v", out)
	}
	if code, _ := h.do(t, "DELETE", "/api/push/devices/99", nil); code != http.StatusNotFound {
		t.Errorf("unknown device: %d", code)
	}
}
