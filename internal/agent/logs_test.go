package agent

import "testing"

func TestStripANSI(t *testing.T) {
	cases := map[string]string{
		"plain":                             "plain",
		"\x1b[31mred\x1b[0m text":           "red text",
		"\x1b[1;32mINFO\x1b[0m ok":          "INFO ok",
		"\x1b]0;title\x07after":             "after",
		"cursor\x1b[2Kcleared\x1b[?25h end": "cursorcleared end",
	}
	for in, want := range cases {
		if got := StripANSI(in); got != want {
			t.Errorf("StripANSI(%q) = %q, want %q", in, got, want)
		}
	}
}
