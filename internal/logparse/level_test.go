package logparse

import "testing"

func TestDetect(t *testing.T) {
	cases := []struct {
		stream, msg, want string
	}{
		{"out", `{"level":"error","msg":"boom"}`, Error},
		{"out", `{"lvl":"warning","msg":"slow"}`, Warn},
		{"out", `{"level":30,"msg":"pino info"}`, Info},
		{"out", `{"level":50,"msg":"pino error"}`, Error},
		{"out", `{"log":{"level":"debug"},"message":"ecs"}`, Debug},
		{"out", `{"event":"job.start","batch":500}`, ""},
		{"out", `time=2024-01-01T00:00:00Z level=warn msg="disk almost full"`, Warn},
		{"out", `ERROR request timeout after 30000ms`, Error},
		{"out", `2024/05/01 10:00:00 [error] 12#12: upstream timed out`, Error},
		{"out", `[WARN] heap usage 1.71 GB`, Warn},
		{"out", `WARNING: no swap limit support`, Warn},
		{"out", `2024-05-01 10:00:00.123 UTC [1] LOG:  checkpoint starting`, Info},
		{"out", `2024-05-01 10:00:00.123 UTC [1] FATAL:  password authentication failed`, Fatal},
		{"out", `E0501 10:00:00.000000       1 controller.go:12] sync failed`, Error},
		{"out", `INFO:     Uvicorn running on http://0.0.0.0:8000`, Info},
		{"out", `12:00:01 DEBUG cache miss key=thumb`, Debug},
		{"out", `there was no error today`, ""},
		{"out", `GET /v1/photos 200 41ms`, ""},
		{"err", `panic: runtime error: index out of range`, Fatal},
		{"err", `some text on stderr`, Error},
		{"err", `[INFO] started on stderr`, Info},
	}
	for _, c := range cases {
		if got := Detect(c.stream, c.msg); got != c.want {
			t.Errorf("Detect(%q, %q) = %q, want %q", c.stream, c.msg, got, c.want)
		}
	}
}

func TestRank(t *testing.T) {
	for _, l := range []string{"", Debug, Info, Warn, Error} {
		if FromRank(Rank(l)) != l {
			t.Errorf("round trip %q", l)
		}
	}
}

func TestTraceFatalAndOrder(t *testing.T) {
	for _, c := range []struct{ msg, want string }{
		{`{"level":"trace","msg":"x"}`, Trace},
		{`{"level":60,"msg":"x"}`, Fatal},
		{`{"level":10,"msg":"x"}`, Trace},
		{`{"level":20,"msg":"x"}`, Debug},
		{"TRACE entering handler", Trace},
		{"[critical] disk gone", Fatal},
		// Serilog and friends (Sonarr, Radarr, Jellyfin).
		{"[22:14:02] [INF] ImportListSyncService: done", Info},
		{"[22:14:02] [WRN] DownloadDecisionMaker: slow", Warn},
		{"[22:14:02 ERR] request failed", Error},
		{"[22:14:02] [DBG] tick", Debug},
		{"[22:14:02] [FTL] host terminated", Fatal},
		{"temperature inf at sensor", ""},
	} {
		if got := Detect("out", c.msg); got != c.want {
			t.Errorf("Detect(%q) = %q, want %q", c.msg, got, c.want)
		}
	}
	// Stored numbers keep their old meaning; severity orders trace lowest.
	if Rank(Error) != 4 || Rank(Fatal) != 5 || Rank(Trace) != 6 || FromRank(6) != Trace {
		t.Fatal("stored level numbers changed")
	}
	if !(Severity(Trace) < Severity(Debug) && Severity(Error) < Severity(Fatal)) {
		t.Fatal("severity order")
	}
	if got := AtLeast(Error); len(got) != 2 || got[0] != 4 || got[1] != 5 {
		t.Fatalf("AtLeast(error) = %v", got)
	}
}
