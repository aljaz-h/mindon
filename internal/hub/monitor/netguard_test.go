package monitor

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestChecksRefuseMetadata(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := checkHTTP(ctx, Config{URL: "http://169.254.169.254/latest/meta-data/", JSONPath: "x"}, 2*time.Second)
	if r.OK || !strings.Contains(r.Msg, "metadata") {
		t.Fatalf("HTTP to metadata: %+v", r)
	}
	if r := checkTCP(ctx, Config{Host: "169.254.169.254", Port: 80}); r.OK || !strings.Contains(r.Msg, "metadata") {
		t.Fatalf("TCP to metadata: %+v", r)
	}
}
