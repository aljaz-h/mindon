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

func TestPublicDialerStaysOnTheInternet(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "10.0.0.5", "192.168.1.1", "172.17.0.1", "100.64.0.1", "169.254.169.254", "fd00::1", "0.0.0.0", "::ffff:10.0.0.1"} {
		if public(net.ParseIP(ip)) {
			t.Errorf("%s counts as public", ip)
		}
	}
	for _, ip := range []string{"8.8.8.8", "2001:4860:4860::8888"} {
		if !public(net.ParseIP(ip)) {
			t.Errorf("%s refused", ip)
		}
	}
}
