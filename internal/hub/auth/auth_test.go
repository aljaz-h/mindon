package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$") {
		t.Fatalf("unexpected hash %q", h)
	}
	if ok, _ := CheckPassword(h, "correct horse"); !ok {
		t.Error("right password rejected")
	}
	if ok, _ := CheckPassword(h, "wrong"); ok {
		t.Error("wrong password accepted")
	}
	if _, err := CheckPassword("garbage", "x"); err == nil {
		t.Error("expected error for malformed hash")
	}
}

func TestTokens(t *testing.T) {
	a, b := NewToken("mdn_"), NewToken("mdn_")
	if a == b || !strings.HasPrefix(a, "mdn_") {
		t.Fatal("tokens must be unique and prefixed")
	}
	if HashToken(a) == HashToken(b) || HashToken(a) != HashToken(a) {
		t.Fatal("hash must be stable and distinct")
	}
	if r := Redact(a); !strings.Contains(r, "…") || len(r) > 20 {
		t.Fatalf("redact %q", r)
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	now := time.Now()
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if !l.Allow("ip") {
			t.Fatalf("attempt %d refused", i)
		}
	}
	if l.Allow("ip") {
		t.Fatal("4th attempt allowed")
	}
	if !l.Allow("other") {
		t.Fatal("other key refused")
	}
	now = now.Add(2 * time.Minute)
	if !l.Allow("ip") {
		t.Fatal("attempt after window refused")
	}
}
