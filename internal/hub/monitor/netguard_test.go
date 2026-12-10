package monitor

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestMetadataAddressesBlocked(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := checkHTTP(ctx, Config{URL: "http://169.254.169.254/latest/meta-data/", JSONPath: "x"}, 2*time.Second)
	if r.OK || !strings.Contains(r.Msg, "metadata") {
		t.Fatalf("HTTP to metadata: %+v", r)
	}
	if r := checkTCP(ctx, Config{Host: "169.254.169.254", Port: 80}); r.OK || !strings.Contains(r.Msg, "metadata") {
		t.Fatalf("TCP to metadata: %+v", r)
	}
	for _, ip := range []string{"169.254.169.254", "fe80::1", "fd00:ec2::254", "100.100.100.200"} {
		if !blockedAddress(net.ParseIP(ip)) {
			t.Errorf("%s not blocked", ip)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.1", "100.64.0.1", "8.8.8.8"} {
		if blockedAddress(net.ParseIP(ip)) {
			t.Errorf("%s blocked", ip)
		}
	}
}
