package auth

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B, SHA-1 vectors (secret "12345678901234567890"), last
// six digits.
func TestTOTPVectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	cases := map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"}
	for ts, want := range cases {
		got, err := TOTPCode(secret, ts/30)
		if err != nil || got != want {
			t.Errorf("t=%d: got %s (%v), want %s", ts, got, err, want)
		}
	}
}

func TestCheckTOTPDrift(t *testing.T) {
	s := NewTOTPSecret()
	now := time.Unix(1_700_000_000, 0)
	prev, _ := TOTPCode(s, TOTPStep(now)-1)
	if step, ok := CheckTOTP(s, prev, now); !ok || step != TOTPStep(now)-1 {
		t.Fatalf("previous step should be accepted")
	}
	old, _ := TOTPCode(s, TOTPStep(now)-3)
	if _, ok := CheckTOTP(s, old, now); ok {
		t.Fatalf("code from 90 s ago accepted")
	}
	if _, ok := CheckTOTP(s, "12345", now); ok {
		t.Fatal("short code accepted")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := NewRecoveryCodes(10)
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 14 || strings.Count(c, "-") != 2 || seen[c] {
			t.Fatalf("bad code %q", c)
		}
		seen[c] = true
	}
	if NormalizeRecoveryCode(" K7H2-9XQ4 mw3p ") != "k7h29xq4mw3p" {
		t.Fatal("normalize")
	}
}

func TestQRCode(t *testing.T) {
	png, err := QRCodePNG(TOTPURI(NewTOTPSecret(), "a@example.com", "Mindon"))
	if err != nil || len(png) < 100 || string(png[1:4]) != "PNG" {
		t.Fatalf("qr: %v", err)
	}
}
