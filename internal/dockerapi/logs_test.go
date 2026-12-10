package dockerapi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func readAll(t *testing.T, r *LogReader) []LogLine {
	t.Helper()
	var out []LogLine
	for {
		l, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
}

func TestLogReaderMultiplexed(t *testing.T) {
	var b bytes.Buffer
	b.Write(frame(1, "2026-12-10T10:00:00.123456789Z hello\n"))
	b.Write(frame(2, "2026-12-10T10:00:01.000000000Z oops\r\n"))
	// One line split across two frames, then two lines in one frame.
	b.Write(frame(1, "2026-12-10T10:00:02.000000000Z par"))
	b.Write(frame(1, "tial\n2026-12-10T10:00:03.000000000Z a\n2026-12-10T10:00:04.000000000Z b\n"))
	b.Write(frame(1, "2026-12-10T10:00:05.000000000Z no newline at end"))
	lines := readAll(t, NewLogReader(&b, false))
	want := []string{"hello", "oops", "partial", "a", "b", "no newline at end"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines: %+v", len(lines), lines)
	}
	for i, w := range want {
		if lines[i].Text != w {
			t.Errorf("line %d = %q, want %q", i, lines[i].Text, w)
		}
	}
	if !lines[1].Stderr || lines[0].Stderr {
		t.Error("stream not tracked")
	}
	if lines[0].Time.Nanosecond() != 123456789 {
		t.Errorf("timestamp not parsed: %v", lines[0].Time)
	}
}

func TestLogReaderTTYAndLongLines(t *testing.T) {
	long := strings.Repeat("x", MaxLineBytes*2)
	in := "2026-12-10T10:00:00Z short\r\n2026-12-10T10:00:01Z " + long + "\n2026-12-10T10:00:02Z after\n"
	lines := readAll(t, NewLogReader(strings.NewReader(in), true))
	if len(lines) != 3 || lines[0].Text != "short" || lines[2].Text != "after" {
		t.Fatalf("got %+v", lines)
	}
	if n := len(lines[1].Text); n > MaxLineBytes+40 || n < MaxLineBytes {
		t.Fatalf("long line length %d", n)
	}
}
