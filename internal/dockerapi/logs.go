package dockerapi

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"time"
)

// MaxLineBytes caps one log line; the rest of a longer line is dropped.
const MaxLineBytes = 16 << 10

// LogLine is one line of container output.
type LogLine struct {
	Time   time.Time
	Stderr bool
	Text   string
}

// LogReader splits a /logs response (requested with timestamps=1) into lines.
// Containers without a TTY get a multiplexed stream with an 8-byte header per
// frame; TTY containers get raw bytes, all on stdout.
type LogReader struct {
	r       *bufio.Reader
	tty     bool
	bufs    [2][]byte // partial lines per stream
	queue   []LogLine
	last    time.Time
	hdr     [8]byte
	skip    [2]bool // dropping the tail of an over-long line
	flushed bool
}

// NewLogReader wraps a log stream.
func NewLogReader(r io.Reader, tty bool) *LogReader {
	return &LogReader{r: bufio.NewReaderSize(r, 64<<10), tty: tty}
}

// Next returns the next complete line. It returns io.EOF after the last line.
func (l *LogReader) Next() (LogLine, error) {
	for len(l.queue) == 0 {
		if err := l.fill(); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				if !l.flushed {
					l.flushed = true
					l.flush(0)
					l.flush(1)
					if len(l.queue) > 0 {
						break
					}
				}
				return LogLine{}, io.EOF
			}
			return LogLine{}, err
		}
	}
	ln := l.queue[0]
	l.queue = l.queue[1:]
	return ln, nil
}

// Buffered reports whether a line can be returned without blocking on the
// underlying reader, so callers can batch lines that arrived together.
func (l *LogReader) Buffered() bool { return len(l.queue) > 0 || l.r.Buffered() > 0 }

func (l *LogReader) fill() error {
	if l.tty {
		chunk := make([]byte, 32<<10)
		n, err := l.r.Read(chunk)
		if n > 0 {
			l.feed(0, chunk[:n])
		}
		return err
	}
	if _, err := io.ReadFull(l.r, l.hdr[:]); err != nil {
		return err
	}
	stream := 0
	if l.hdr[0] == 2 {
		stream = 1
	}
	size := binary.BigEndian.Uint32(l.hdr[4:])
	payload := make([]byte, size)
	if _, err := io.ReadFull(l.r, payload); err != nil {
		return err
	}
	l.feed(stream, payload)
	return nil
}

func (l *LogReader) feed(stream int, p []byte) {
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			l.append(stream, p)
			return
		}
		l.append(stream, p[:i])
		p = p[i+1:]
		if l.skip[stream] {
			l.skip[stream] = false
			l.bufs[stream] = l.bufs[stream][:0]
			continue
		}
		l.flush(stream)
	}
}

func (l *LogReader) append(stream int, p []byte) {
	if l.skip[stream] {
		return
	}
	room := MaxLineBytes + 40 - len(l.bufs[stream]) // + timestamp prefix
	if len(p) > room {
		p = p[:max(room, 0)]
		l.bufs[stream] = append(l.bufs[stream], p...)
		l.flush(stream)
		l.skip[stream] = true
		return
	}
	l.bufs[stream] = append(l.bufs[stream], p...)
}

func (l *LogReader) flush(stream int) {
	b := l.bufs[stream]
	l.bufs[stream] = b[:0]
	if len(b) == 0 {
		return
	}
	ts, text := splitTimestamp(b)
	if ts.IsZero() {
		ts = l.last
	} else {
		l.last = ts
	}
	if ts.IsZero() {
		ts = time.Now()
	}
	l.queue = append(l.queue, LogLine{Time: ts, Stderr: stream == 1, Text: string(bytes.TrimRight(text, "\r"))})
}

// splitTimestamp parses the RFC 3339 prefix Docker adds with timestamps=1.
func splitTimestamp(b []byte) (time.Time, []byte) {
	sp := bytes.IndexByte(b, ' ')
	if sp < 20 || sp > 40 {
		return time.Time{}, b
	}
	t, err := time.Parse(time.RFC3339Nano, string(b[:sp]))
	if err != nil {
		return time.Time{}, b
	}
	return t, b[sp+1:]
}
