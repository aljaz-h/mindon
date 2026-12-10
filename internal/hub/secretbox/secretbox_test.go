package secretbox

import (
	"errors"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	b, err := New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := b.Seal([]byte(`{"token":"abc"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "abc") || !strings.HasPrefix(s, "v1:") {
		t.Fatalf("not sealed: %s", s)
	}
	got, err := b.Open(s)
	if err != nil || string(got) != `{"token":"abc"}` {
		t.Fatalf("open = %q, %v", got, err)
	}
	other, _ := New([]byte("another secret, also long enough!!"))
	if _, err := other.Open(s); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("wrong key: %v", err)
	}
}
