package agent

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"

	"github.com/aljaz-h/mindon/internal/dockerapi"
)

func TestCPUStatesAddUpAndMoveGuestOut(t *testing.T) {
	a := cpu.TimesStat{User: 100, System: 50, Idle: 800, Iowait: 10, Guest: 0}
	b := cpu.TimesStat{User: 160, System: 70, Idle: 910, Iowait: 20, Guest: 20}
	out := map[string]float64{}
	cpuStates(a, b, out)
	sum := 0.0
	for k, v := range out {
		if !strings.HasPrefix(k, "cpu|") {
			t.Fatalf("unexpected key %s", k)
		}
		sum += v
	}
	if sum < 99.99 || sum > 100.01 {
		t.Fatalf("states add up to %v", sum)
	}
	// 60 user ticks of which 20 were a guest: 40 user, 20 other, of 200.
	near := func(k string, v float64) bool { return math.Abs(out[k]-v) < 1e-9 }
	if !near("cpu|user", 20) || !near("cpu|other", 10) || !near("cpu|idle", 55) {
		t.Fatalf("states %v", out)
	}
}

func TestDiskDetail(t *testing.T) {
	a := disk.IOCountersStat{ReadBytes: 0, WriteBytes: 0, ReadCount: 0, WriteCount: 0, ReadTime: 0, WriteTime: 0, IoTime: 0, WeightedIO: 0}
	b := disk.IOCountersStat{ReadBytes: 10 << 20, WriteBytes: 20 << 20, ReadCount: 50, WriteCount: 50, ReadTime: 200, WriteTime: 300, IoTime: 1000, WeightedIO: 5000}
	out := map[string]float64{}
	diskDetail("sda", a, b, 10, out)
	want := map[string]float64{"read": 1 << 20, "write": 2 << 20, "util": 10, "rtime": 2, "wtime": 3, "queue": 0.5, "await": 5}
	for k, v := range want {
		if got := out["disk|sda|"+k]; got != v {
			t.Errorf("%s = %v, want %v", k, got, v)
		}
	}
}

func TestNetByIfaceSkipsVirtual(t *testing.T) {
	in := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 100 1 0 0 0 0 0 0 100 1 0 0 0 0 0 0
  eth0: 5000 10 0 0 0 0 0 0 7000 12 0 0 0 0 0 0
veth12: 9 1 0 0 0 0 0 0 9 1 0 0 0 0 0 0
`
	got := parseNetDevByIface(strings.NewReader(in))
	if len(got) != 1 || got["eth0"] != [2]uint64{5000, 7000} {
		t.Fatalf("got %v", got)
	}
}

func TestSummarizeDockerDisk(t *testing.T) {
	var du dockerapi.DiskUsage
	du.LayersSize = 900
	du.Images = append(du.Images, struct {
		Size       int64 `json:"Size"`
		SharedSize int64 `json:"SharedSize"`
		Containers int64 `json:"Containers"`
	}{Size: 500, SharedSize: 100, Containers: 0}, struct {
		Size       int64 `json:"Size"`
		SharedSize int64 `json:"SharedSize"`
		Containers int64 `json:"Containers"`
	}{Size: 400, SharedSize: 100, Containers: 2})
	d := summarizeDockerDisk(du)
	if d.Images != 900 || d.ImagesReclaimable != 400 {
		t.Fatalf("%+v", d)
	}
}

func TestCollectDetailOnThisMachine(t *testing.T) {
	c := &Collector{}
	ctx := context.Background()
	c.collectDetail(ctx, time.Now(), nil)
	time.Sleep(300 * time.Millisecond)
	out := c.collectDetail(ctx, time.Now(), nil)
	if _, ok := out["cpu|idle"]; !ok {
		t.Fatalf("no CPU states: %v", out)
	}
	if _, ok := out["core|0"]; !ok {
		t.Fatalf("no per-core usage: %v", out)
	}
}

func TestRedactInspectMasksSecretEnv(t *testing.T) {
	v := map[string]any{"Config": map[string]any{"Env": []any{"POSTGRES_PASSWORD=hunter2", "API_TOKEN=abc", "TZ=Europe/Ljubljana", "PATH=/usr/bin"}}}
	out, err := redactInspect(v)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, leak := range []string{"hunter2", "abc"} {
		if strings.Contains(s, leak) {
			t.Fatalf("secret %q in %s", leak, s)
		}
	}
	if !strings.Contains(s, "TZ=Europe/Ljubljana") || !strings.Contains(s, "POSTGRES_PASSWORD=••••••") {
		t.Fatalf("unexpected: %s", s)
	}
}
