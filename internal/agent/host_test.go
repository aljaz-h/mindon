package agent

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestParseNetDev(t *testing.T) {
	in := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 1000 10 0 0 0 0 0 0 1000 10 0 0 0 0 0 0
  eth0: 5000 50 0 0 0 0 0 0 2000 20 0 0 0 0 0 0
veth12: 9999 1 0 0 0 0 0 0 9999 1 0 0 0 0 0 0
 wlan0: 100 1 0 0 0 0 0 0 50 1 0 0 0 0 0 0
`
	rx, tx := parseNetDev(strings.NewReader(in))
	if rx != 5100 || tx != 2050 {
		t.Fatalf("rx/tx = %d/%d, want 5100/2050", rx, tx)
	}
}

func TestRate(t *testing.T) {
	if r := rate(100, 300, 2); r != 100 {
		t.Errorf("rate = %v", r)
	}
	if r := rate(300, 100, 2); r != 0 {
		t.Errorf("reset should give 0, got %v", r)
	}
}

func TestHealthFromStatus(t *testing.T) {
	cases := map[string]string{"Up 2 hours (healthy)": "healthy", "Up 1 min (unhealthy)": "unhealthy", "Up 3 s (health: starting)": "starting", "Exited (0)": ""}
	for in, want := range cases {
		if got := healthFromStatus(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

// TestCollectHost runs against the real machine: it must not fail and must
// produce sensible numbers on the second sample.
func TestCollectHost(t *testing.T) {
	c := NewCollector("", slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := context.Background()
	c.collectHost(ctx)
	m := c.collectHost(ctx)
	if m.MemTotal == 0 || m.MemUsed > m.MemTotal {
		t.Errorf("bad memory %d/%d", m.MemUsed, m.MemTotal)
	}
	if m.CPU < 0 || m.CPU > 100 {
		t.Errorf("bad cpu %v", m.CPU)
	}
	if len(m.Disks) == 0 {
		t.Error("expected at least one disk")
	}
	info := c.SystemInfo(ctx)
	if info.Cores == 0 || info.RAMBytes == 0 {
		t.Errorf("bad info %+v", info)
	}
}
