// Package logparse detects the severity of a log line.
package logparse

import (
	"encoding/json"
	"strings"
)

// Levels, from least to most severe. Empty means unknown.
const (
	Debug = "debug"
	Info  = "info"
	Warn  = "warn"
	Error = "error"
)

// Rank orders levels for "at least" filters: unknown 0 … error 4.
func Rank(level string) int {
	switch level {
	case Debug:
		return 1
	case Info:
		return 2
	case Warn:
		return 3
	case Error:
		return 4
	}
	return 0
}

// FromRank is the inverse of Rank.
func FromRank(r int) string {
	return [...]string{"", Debug, Info, Warn, Error}[min(max(r, 0), 4)]
}

// Detect returns the level of one line. It looks, in order, at a JSON
// "level"-like field, a logfmt level=, a level word near the start of the
// line (ERROR, [warn], E1203, WARNING:), and finally the stream: unlabelled
// lines written to stderr count as errors.
func Detect(stream, msg string) string {
	if l := fromJSON(msg); l != "" {
		return l
	}
	if l := fromLogfmt(msg); l != "" {
		return l
	}
	if l := fromPrefix(msg); l != "" {
		return l
	}
	if stream == "err" {
		return Error
	}
	return ""
}

func normalize(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "error", "err", "eror", "fatal", "panic", "critical", "crit", "alert", "emerg", "emergency", "severe", "e", "f":
		return Error
	case "warn", "warning", "w":
		return Warn
	case "info", "information", "informational", "notice", "log", "i", "n":
		return Info
	case "debug", "trace", "verbose", "dbug", "d", "t", "v":
		return Debug
	}
	return ""
}

// pinoLevel maps numeric levels (pino, bunyan: 10 trace … 60 fatal).
func pinoLevel(n float64) string {
	switch {
	case n >= 50:
		return Error
	case n >= 40:
		return Warn
	case n >= 30:
		return Info
	case n > 0:
		return Debug
	}
	return ""
}

var jsonKeys = []string{"level", "lvl", "severity", "log.level", "loglevel", "levelname", "@l", "status"}

func fromJSON(msg string) string {
	s := strings.TrimSpace(msg)
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' || len(s) > 64<<10 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil {
		return ""
	}
	for _, k := range jsonKeys {
		switch v := m[k].(type) {
		case string:
			if l := normalize(v); l != "" {
				return l
			}
		case float64:
			if k != "status" {
				return pinoLevel(v)
			}
		}
	}
	if lv, ok := m["log"].(map[string]any); ok { // ECS: {"log":{"level":"error"}}
		if v, ok := lv["level"].(string); ok {
			return normalize(v)
		}
	}
	return ""
}

func fromLogfmt(msg string) string {
	for _, key := range []string{"level=", "lvl=", "severity="} {
		i := strings.Index(msg, key)
		if i < 0 || (i > 0 && msg[i-1] != ' ') {
			continue
		}
		v := msg[i+len(key):]
		v = strings.TrimPrefix(v, `"`)
		if j := strings.IndexAny(v, ` "`); j >= 0 {
			v = v[:j]
		}
		if l := normalize(v); l != "" {
			return l
		}
	}
	return ""
}

// fromPrefix looks at the first words of the line, skipping a timestamp.
func fromPrefix(msg string) string {
	head := msg
	if len(head) > 96 {
		head = head[:96]
	}
	words := 0
	for i := 0; i < len(head) && words < 8; {
		for i < len(head) && (head[i] == ' ' || head[i] == '\t' || head[i] == '|') {
			i++
		}
		j := i
		for j < len(head) && head[j] != ' ' && head[j] != '\t' {
			j++
		}
		if j > i {
			if l := levelWord(head[i:j]); l != "" {
				return l
			}
			words++
		}
		i = j
	}
	return ""
}

// levelWord recognises a single token as a level marker. Plain lowercase
// words ("error" inside a sentence) do not count; brackets, colons or upper
// case do.
func levelWord(w string) string {
	if len(w) < 1 || len(w) > 14 {
		return ""
	}
	// [error] <warn> (INFO)
	if (w[0] == '[' || w[0] == '<' || w[0] == '(') && len(w) > 2 {
		inner := strings.TrimRight(w[1:], "]>):")
		if i := strings.IndexAny(inner, "]>)"); i >= 0 {
			inner = inner[:i]
		}
		if len(inner) > 1 {
			return normalize(inner)
		}
		return ""
	}
	bare := strings.TrimRight(w, ":")
	colon := len(bare) < len(w)
	upper := bare == strings.ToUpper(bare)
	// glog / klog: E0102 15:04:05.000000
	if len(bare) == 5 && strings.ContainsRune("EWID", rune(bare[0])) && isDigits(bare[1:]) {
		return normalize(bare[:1])
	}
	if len(bare) < 3 {
		return ""
	}
	if upper || colon {
		switch strings.ToUpper(bare) {
		case "LOG", "NOTICE", "STATEMENT", "DETAIL", "HINT":
			if upper && colon { // PostgreSQL: LOG:  checkpoint starting
				return Info
			}
			return ""
		}
		return normalize(bare)
	}
	return ""
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}
