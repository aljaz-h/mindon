package incidents

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// The memory-hog story from stored data: memory climbs, the kernel kills
// the container, it logged an error, and the site's check fails.
func TestCorrelatorFindsMemoryLimit(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	start := e.now
	const limit = 64 << 20
	var cid int64
	for i := range 10 {
		ts := start.Add(time.Duration(i-10) * 30 * time.Second).UnixMilli()
		ids, err := e.st.SaveContainerMetrics(ctx, "nas", ts, protocol.ContainerMetrics{Containers: []protocol.ContainerStat{{
			DockerID: "abc", Name: "api", State: "running", Status: "Up", Mem: uint64(limit * (0.4 + 0.06*float64(i))), MemLimit: limit}}})
		if err != nil {
			t.Fatal(err)
		}
		cid = ids["api"]
	}
	if _, err := e.st.SaveContainerMetrics(ctx, "nas", start.UnixMilli(), protocol.ContainerMetrics{Containers: []protocol.ContainerStat{{
		DockerID: "abc", Name: "api", State: "exited", Status: "Exited (137) 1 second ago", MemLimit: limit}}}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []store.Event{
		{TS: start.Add(-2 * time.Second).UnixMilli(), SystemID: "nas", ContainerID: cid, Source: "container", Kind: "container.oom", Text: "Container api ran out of memory (OOMKilled)"},
		{TS: start.Add(-time.Second).UnixMilli(), SystemID: "nas", ContainerID: cid, Source: "container", Kind: "container.die", Text: "Container api exited (code 137)"},
	} {
		if _, err := e.st.AddEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	for i, ok := range []bool{true, false, false} {
		ts := start.Add(time.Duration(i) * 20 * time.Second).UnixMilli()
		msg := "200 OK"
		if !ok {
			msg = "connection refused"
		}
		if err := e.st.RecordCheck(ctx, e.mon.ID, store.CheckRecord{TS: ts, OK: ok, Msg: msg}, store.MonitorState{Status: "up", LastCheckAt: ts}); err != nil {
			t.Fatal(err)
		}
	}
	e.down(t)
	logs := func(_ context.Context, sys string, id int64, from, to int64) ([]LogEntry, error) {
		if sys != "nas" || id != cid {
			t.Errorf("logs asked for %s/%d", sys, id)
		}
		base := start.Add(-time.Minute).UnixMilli()
		return []LogEntry{
			{TS: base, Stream: "out", Msg: "serving on :8080"},
			{TS: base + 1000, Stream: "out", Msg: "WARN cache grew to 58 MB"},
			{TS: base + 50000, Stream: "out", Msg: "request ok"},
		}, nil
	}
	c := NewCorrelator(e.st, logs)
	c.Now = func() time.Time { return start.Add(time.Minute) }
	inc := e.incidents(t)[0]
	res, err := c.Run(ctx, inc)
	if err != nil {
		t.Fatal(err)
	}
	if res.Cause.Title != "Container api hit its memory limit" {
		t.Fatalf("cause = %+v", res.Cause)
	}
	ev := strings.Join(res.Cause.Evidence, "; ")
	for _, want := range []string{"OOMKilled", "exit code 137", "of 64 MB limit"} {
		if !strings.Contains(ev, want) {
			t.Errorf("evidence lacks %q: %s", want, ev)
		}
	}
	kinds := map[string]string{}
	for _, x := range res.Events {
		kinds[x.Kind] = x.Text
	}
	for _, k := range []string{"c.container.memory", "c.container.oom", "c.container.die", "c.log", "c.check.fail"} {
		if _, ok := kinds[k]; !ok {
			t.Errorf("timeline lacks %s: %v", k, kinds)
		}
	}
	if !strings.Contains(kinds["c.log"], "WARN cache grew") {
		t.Errorf("log line = %q", kinds["c.log"])
	}
	if res.Summary != "affects 1 monitor, 1 container, 1 host" {
		t.Errorf("summary = %q", res.Summary)
	}

	// Through the manager: entries are stored once, and re-running doesn't
	// duplicate them.
	e.m.Correlator = c
	for range 2 {
		if err := e.m.Correlate(ctx, inc.ID); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := e.st.Incident(ctx, inc.ID)
	if got.LikelyCause != res.Cause.Title {
		t.Fatalf("likely cause not saved: %+v", got)
	}
	stored, _ := e.st.IncidentEvents(ctx, inc.ID)
	n := 0
	for _, x := range stored {
		if x.Kind == "c.container.oom" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("oom entry stored %d times", n)
	}
}

func TestLikelyCauseRules(t *testing.T) {
	base := func() *facts {
		return &facts{oom: map[string]int64{}, exitCodes: map[string]int{}, restartedLate: map[string]bool{}, memPeak: map[string]float64{},
			memLimit: map[string]float64{}, hostMemPeak: map[string]float64{}, diskPeak: map[string]float64{}, hostOffline: map[string]bool{},
			logErrors: map[string]string{}, stopped: map[string]bool{}, updated: map[string]string{}, sysNames: map[string]string{"s": "nas-01"}}
	}
	cts := []containerRef{{SystemID: "s", Name: "db"}}
	cases := []struct {
		name string
		set  func(f *facts)
		want string
	}{
		{"exit 137 near limit", func(f *facts) { f.exitCodes["db"], f.memPeak["db"], f.memLimit["db"] = 137, 97, 1<<30 }, "Container db hit its memory limit"},
		{"exit 137 far from limit is a kill", func(f *facts) {
			f.exitCodes["db"], f.memPeak["db"], f.memLimit["db"], f.stopped["db"] = 137, 30, 1<<30, true
		}, "Container db crashed"},
		{"disk full", func(f *facts) { f.diskPeak["s"] = 98.5 }, "Disk full on nas-01"},
		{"crashed", func(f *facts) { f.exitCodes["db"], f.stopped["db"] = 1, true }, "Container db crashed"},
		{"restarted is not crashed", func(f *facts) { f.exitCodes["db"], f.stopped["db"], f.restartedLate["db"] = 1, true, true }, ""},
		{"tls", func(f *facts) {
			f.checkErrors = []string{"tls: failed to verify certificate: x509: certificate has expired"}
		}, "TLS certificate problem"},
		{"dns", func(f *facts) { f.checkErrors = []string{"dial tcp: lookup api.example.com: no such host"} }, "DNS lookup failed"},
		{"offline", func(f *facts) { f.hostOffline["s"] = true }, "Host nas-01 went offline"},
		{"updated", func(f *facts) { f.updated["db"] = "Container db updated: 16.2 → 17.0" }, "Container db was just updated"},
		{"crash after update is still a crash", func(f *facts) {
			f.exitCodes["db"], f.stopped["db"], f.updated["db"] = 1, true, "Container db updated: 16.2 → 17.0"
		}, "Container db crashed"},
	}
	for _, c := range cases {
		f := base()
		c.set(f)
		if got := likelyCause(f, cts, []string{"s"}).Title; got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
