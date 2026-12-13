package logs

import (
	"reflect"
	"testing"

	"github.com/aljaz-h/mindon/internal/protocol"
)

func lines(spec ...any) []protocol.LogLine {
	var out []protocol.LogLine
	for i := 0; i < len(spec); i += 2 {
		out = append(out, protocol.LogLine{TS: int64(spec[i].(int)), Msg: spec[i+1].(string)})
	}
	return out
}

func msgs(ls []protocol.LogLine) []string {
	out := []string{}
	for _, l := range ls {
		out = append(out, l.Msg)
	}
	return out
}

func TestFollowerKeepsBurstsAndResumesExactly(t *testing.T) {
	f := &follower{}
	if since := f.startStream(); since != 1 {
		t.Fatalf("first stream since %d, want 1", since)
	}
	// Lines sharing a millisecond, and a stderr line a little out of order,
	// are all kept within one stream.
	got := msgs(f.fresh(lines(100, "a", 100, "b", 100, "c", 99, "late err", 101, "d", 101, "e")))
	if want := []string{"a", "b", "c", "late err", "d", "e"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("first stream kept %v, want %v", got, want)
	}

	// Reconnect: the stream starts at 101 and repeats d and e first.
	if since := f.startStream(); since != 101 {
		t.Fatalf("resume since %d, want 101", since)
	}
	got = msgs(f.fresh(lines(100, "c", 101, "d", 101, "e", 101, "f", 102, "g")))
	if want := []string{"f", "g"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after reconnect kept %v, want %v", got, want)
	}
	// Once caught up, a same-time line is new, not a repeat.
	got = msgs(f.fresh(lines(102, "h")))
	if want := []string{"h"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("caught up kept %v, want %v", got, want)
	}
}
