package relay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aljaz-h/mindon/internal/protocol"
)

type sink struct{ got []protocol.Envelope }

func (s *sink) Send(_ context.Context, e protocol.Envelope) error {
	s.got = append(s.got, e)
	return nil
}

func chunk(sub string, end bool) protocol.Envelope {
	e, _ := protocol.New(protocol.TypeLogsChunk, protocol.LogsChunk{Sub: sub, End: end, Lines: []protocol.LogLine{{Msg: "x"}}})
	return e
}

func TestStreamsRouteAndEnd(t *testing.T) {
	r := New()
	ctx := context.Background()
	if _, err := r.Subscribe(ctx, "a", protocol.LogsSubscribe{}, func(protocol.LogsChunk) {}); !errors.Is(err, ErrOffline) {
		t.Fatalf("offline subscribe: %v", err)
	}
	la, lb := &sink{}, &sink{}
	r.Attach("a", la)
	r.Attach("b", lb)
	var got []protocol.LogsChunk
	cancel, err := r.Subscribe(ctx, "a", protocol.LogsSubscribe{DockerID: "c1"}, func(c protocol.LogsChunk) { got = append(got, c) })
	if err != nil {
		t.Fatal(err)
	}
	var req protocol.LogsSubscribe
	_ = la.got[0].Decode(&req)
	if req.Sub == "" || req.DockerID != "c1" {
		t.Fatalf("request %+v", req)
	}
	r.Handle("b", chunk(req.Sub, false)) // another agent cannot answer this stream
	r.Handle("a", chunk(req.Sub, false))
	if len(got) != 1 {
		t.Fatalf("got %d chunks", len(got))
	}
	r.Detach("a", lb) // not the current link: ignored
	if !r.Online("a") {
		t.Fatal("wrong link detached a")
	}
	r.Detach("a", la)
	if len(got) != 2 || !got[1].End || got[1].Error == "" {
		t.Fatalf("detach should end the stream: %+v", got)
	}
	cancel() // already ended: must not send an unsubscribe
	if len(la.got) != 1 {
		t.Fatalf("unexpected messages %d", len(la.got))
	}
}

func TestRunTimesOut(t *testing.T) {
	r := New()
	r.Attach("a", &sink{})
	start := time.Now()
	if _, err := r.Run(context.Background(), "a", protocol.ActionRun{Action: "stop"}, 100*time.Millisecond); err == nil || time.Since(start) > time.Second {
		t.Fatalf("expected a timeout, got %v", err)
	}
}
