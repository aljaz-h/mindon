package agent

import (
	"strings"
	"testing"

	smart "github.com/anatol/smart.go"

	"github.com/aljaz-h/mindon/internal/protocol"
)

func TestParseGPUs(t *testing.T) {
	list, err := parseGPUs("0, NVIDIA GeForce RTX 3060, 37, 4210, 12288, 61, 98.42\n1, Tesla P4, [N/A], 0, 7680, 40, [Not Supported]\n")
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	g := list[0]
	if g.Name != "NVIDIA GeForce RTX 3060" || *g.Util != 37 || g.MemUsed != 4210<<20 || g.MemTotal != 12288<<20 || *g.Temp != 61 || *g.Power != 98.42 {
		t.Errorf("first card: %+v", g)
	}
	if list[1].Util != nil || list[1].Power != nil {
		t.Errorf("missing values must stay unset: %+v", list[1])
	}
	if _, err := parseGPUs("NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver."); err == nil {
		t.Error("an error message parsed as a card")
	}
}

func TestJudgeDisks(t *testing.T) {
	attr := func(cur uint8, raw uint64, flags uint16) smart.AtaSmartAttr {
		return smart.AtaSmartAttr{Current: cur, ValueRaw: raw, Flags: flags}
	}
	sata := func(a map[uint8]smart.AtaSmartAttr, lim map[uint8]uint8, ssd bool) protocol.DiskHealth {
		var d protocol.DiskHealth
		judgeSATA(a, lim, ssd, &d)
		return d
	}
	if d := sata(map[uint8]smart.AtaSmartAttr{5: attr(100, 0, 1), 177: attr(88, 90, 0)}, map[uint8]uint8{5: 10}, true); d.Status != protocol.DiskOK || d.Wear == nil || *d.Wear != 12 {
		t.Errorf("healthy SSD: %+v", d)
	}
	if d := sata(map[uint8]smart.AtaSmartAttr{5: attr(98, 16, 1)}, map[uint8]uint8{5: 10}, false); d.Status != protocol.DiskWarn || d.Errors != 16 || d.Wear != nil {
		t.Errorf("reallocated sectors: %+v", d)
	}
	if d := sata(map[uint8]smart.AtaSmartAttr{5: attr(8, 2000, 1)}, map[uint8]uint8{5: 10}, false); d.Status != protocol.DiskFailing {
		t.Errorf("past the limit: %+v", d)
	}
	nvme := func(l smart.NvmeSMARTLog) protocol.DiskHealth {
		var d protocol.DiskHealth
		judgeNVMe(&l, &d)
		return d
	}
	if d := nvme(smart.NvmeSMARTLog{Temperature: 317, AvailSpare: 100, SpareThresh: 10, PercentUsed: 4}); d.Status != protocol.DiskOK || *d.Temp != 44 {
		t.Errorf("healthy NVMe: %+v", d)
	}
	if d := nvme(smart.NvmeSMARTLog{CritWarning: 1 << 3, AvailSpare: 100, SpareThresh: 10}); d.Status != protocol.DiskFailing || !strings.Contains(d.Reasons[0], "read-only") {
		t.Errorf("read-only NVMe: %+v", d)
	}
	if d := nvme(smart.NvmeSMARTLog{AvailSpare: 100, SpareThresh: 10, PercentUsed: 104}); d.Status != protocol.DiskWarn {
		t.Errorf("worn NVMe: %+v", d)
	}
	for m, want := range map[smart.AtaPowerMode]bool{0x00: true, 0xff: false, 0x80: false} {
		if asleep(m) != want {
			t.Errorf("power mode %#x (%s): asleep = %v", uint8(m), m, !want)
		}
	}
}

func TestColorsOnly(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                                  "",
		"\x1b[31mred\x1b[0m":                     "\x1b[31mred\x1b[0m",
		"\x1b[2K\x1b[1;32mok\x1b[0m\x1b[1A":      "\x1b[1;32mok\x1b[0m",
		"\x1b[2Konly cursor":                     "",
		"\x1b]0;title\x07\x1b[33mwarn":           "\x1b[33mwarn",
		"\x1b]8;;http://x\x1b\\link\x1b]8;;\x07": "",
	} {
		if got := colorsOnly(in); got != want {
			t.Errorf("colorsOnly(%q) = %q, want %q", in, got, want)
		}
	}
}
