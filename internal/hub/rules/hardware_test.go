package rules

import (
	"strings"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

func TestHardwareRules(t *testing.T) {
	now := time.Now()
	hot := 88.0
	read := func(metric string, h protocol.HostMetrics) reading {
		return systemReading(store.AlertRule{Metric: metric, Operator: ">", Threshold: 85}, store.System{Name: "nas"}, ingest.Snapshot{HostTS: now.UnixMilli(), Host: &h}, true, now)
	}
	if r := read("disk_health", protocol.HostMetrics{}); r.known {
		t.Error("no disk data must not count as healthy")
	}
	if r := read("disk_health", protocol.HostMetrics{DiskHealth: []protocol.DiskHealth{{Name: "sda", Status: protocol.DiskUnknown}}}); r.known {
		t.Error("an unreadable disk must not count as healthy")
	}
	if r := read("disk_health", protocol.HostMetrics{DiskHealth: []protocol.DiskHealth{{Name: "sda", Status: protocol.DiskOK}, {Name: "sdb", Status: protocol.DiskFailing, Reasons: []string{"read-only"}}}}); !r.cond || !strings.Contains(r.what, "sdb is failing: read-only") {
		t.Errorf("failing disk: %+v", r)
	}
	if r := read("gpu_temperature", protocol.HostMetrics{}); r.known {
		t.Error("no GPU")
	}
	if r := read("gpu_temperature", protocol.HostMetrics{GPUs: []protocol.GPU{{Name: "RTX", Temp: &hot}}}); !r.cond || r.what != "GPU temperature on nas (RTX) at 88°C" {
		t.Errorf("hot GPU: %+v", r)
	}
}

func TestDiskRuleReachesExistingInstalls(t *testing.T) {
	rig, _ := newRig(t)
	ctx := t.Context()
	builtins := func() (n, disk int) {
		list, err := rig.st.AlertRules(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range list {
			if r.Builtin == "disk_health" {
				disk++
			}
		}
		return len(list), disk
	}
	if err := rig.st.SetKV(ctx, "rules_seeded", "1"); err != nil { // as 0.9 left it, defaults deleted by the user
		t.Fatal(err)
	}
	before, _ := builtins()
	for range 2 {
		if err := SeedDefaults(ctx, rig.st); err != nil {
			t.Fatal(err)
		}
		if n, disk := builtins(); n != before+1 || disk != 1 {
			t.Fatalf("%d rules (%d before), %d disk rules", n, before, disk)
		}
	}
}
