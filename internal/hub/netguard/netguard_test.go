package netguard

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestMetadataAddressesBlocked(t *testing.T) {
	for _, ip := range []string{"169.254.169.254", "fe80::1", "fd00:ec2::254", "100.100.100.200"} {
		if !Blocked(net.ParseIP(ip)) {
			t.Errorf("%s not blocked", ip)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.1", "100.64.0.1", "8.8.8.8"} {
		if Blocked(net.ParseIP(ip)) {
			t.Errorf("%s blocked", ip)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := Dialer().DialContext(ctx, "tcp", "169.254.169.254:80"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("dial metadata: %v", err)
	}
}
