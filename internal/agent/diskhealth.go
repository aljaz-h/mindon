package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	smart "github.com/anatol/smart.go"

	"github.com/aljaz-h/mindon/internal/protocol"
)

const diskHealthEvery = 30 * time.Minute

// diskHealthCache reads SMART data in the background, when turned on. It
// needs raw access to the disks, so it is never on by default.
type diskHealthCache struct {
	mu      sync.Mutex
	on      bool
	last    []protocol.DiskHealth
	tried   time.Time
	running bool
}

// EnableDiskHealth turns on reading the disks' own health data (SMART).
func (c *Collector) EnableDiskHealth() {
	c.smart.mu.Lock()
	c.smart.on = true
	c.smart.mu.Unlock()
}

func (c *Collector) diskHealth() []protocol.DiskHealth {
	h := &c.smart
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.on && !h.running && time.Since(h.tried) > diskHealthEvery {
		h.running, h.tried = true, time.Now()
		prev := h.last
		go func() {
			list := readDiskHealth(prev)
			for _, d := range list {
				if d.Error != "" {
					c.log.Warn("disk health", "disk", d.Name, "err", d.Error)
				}
			}
			h.mu.Lock()
			h.last, h.running = list, false
			h.mu.Unlock()
		}()
	}
	return h.last
}

var (
	sataName = regexp.MustCompile(`^sd[a-z]+$`)
	nvmeName = regexp.MustCompile(`^(nvme\d+)n\d+$`)
)

// readDiskHealth reads every SATA and NVMe disk. A sleeping disk is left
// asleep and keeps its previous reading.
func readDiskHealth(prev []protocol.DiskHealth) []protocol.DiskHealth {
	entries, _ := os.ReadDir(filepath.Join(hostSys(), "block"))
	out := []protocol.DiskHealth{}
	seen := map[string]bool{}
	for _, e := range entries {
		var d protocol.DiskHealth
		if m := nvmeName.FindStringSubmatch(e.Name()); m != nil {
			if seen[m[1]] {
				continue // a second namespace on the same drive
			}
			seen[m[1]] = true
			d = readNVMe(m[1], e.Name())
		} else if sataName.MatchString(e.Name()) {
			d = readSATA(e.Name())
		} else {
			continue
		}
		if d.Asleep {
			if i := slices.IndexFunc(prev, func(p protocol.DiskHealth) bool { return p.Name == d.Name && p.Error == "" }); i >= 0 {
				d = prev[i]
				d.Asleep = true
			}
		} else {
			d.At = time.Now().UnixMilli()
		}
		out = append(out, d)
	}
	return out
}

// explain turns an access error into what to do about it.
func explain(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "the disk's device is not passed to the container"
	case errors.Is(err, fs.ErrPermission):
		return "no permission to read the disk (needs the device and SYS_RAWIO, or SYS_ADMIN for NVMe)"
	}
	return err.Error()
}

func readNVMe(ctrl, ns string) protocol.DiskHealth {
	d := protocol.DiskHealth{Name: ctrl, Type: "nvme", Status: protocol.DiskUnknown}
	dev, err := smart.OpenNVMe("/dev/" + ctrl)
	if err != nil {
		if dev, err = smart.OpenNVMe("/dev/" + ns); err != nil {
			d.Error = explain(err)
			return d
		}
	}
	defer dev.Close()
	id, _, err := dev.Identify()
	if err != nil {
		d.Error = explain(err)
		return d
	}
	d.Model, d.Serial = clean(id.ModelNumber()), clean(id.SerialNumber())
	log, err := dev.ReadSMART()
	if err != nil {
		d.Error = explain(err)
		return d
	}
	judgeNVMe(log, &d)
	return d
}

// judgeNVMe fills in a drive's readings and what they say about it.
func judgeNVMe(l *smart.NvmeSMARTLog, d *protocol.DiskHealth) {
	if l.Temperature > 273 {
		t := float64(l.Temperature) - 273
		d.Temp = &t
	}
	wear := float64(l.PercentUsed)
	d.Wear = &wear
	d.PowerOnHours = l.PowerOnHours.Val[0]
	d.Written = l.DataUnitsWritten.Val[0] * 512_000
	d.Errors = l.MediaErrors.Val[0]
	d.Status = protocol.DiskOK
	fail := func(s string) { d.Status = protocol.DiskFailing; d.Reasons = append(d.Reasons, s) }
	warn := func(s string) {
		if d.Status == protocol.DiskOK {
			d.Status = protocol.DiskWarn
		}
		d.Reasons = append(d.Reasons, s)
	}
	// Critical warning bits, NVMe Base Specification figure 207.
	if l.CritWarning&(1<<0) != 0 || (l.SpareThresh > 0 && l.AvailSpare < l.SpareThresh) {
		fail(fmt.Sprintf("spare space is used up (%d%% left)", l.AvailSpare))
	}
	if l.CritWarning&(1<<1) != 0 {
		warn("temperature is outside its limits")
	}
	if l.CritWarning&(1<<2) != 0 {
		fail("the drive reports it is no longer reliable")
	}
	if l.CritWarning&(1<<3) != 0 {
		fail("the drive switched to read-only")
	}
	if l.CritWarning&(1<<4) != 0 {
		fail("the drive's power-loss backup failed")
	}
	if l.PercentUsed >= 90 {
		warn(fmt.Sprintf("%d%% of its rated life is used", l.PercentUsed))
	}
	if d.Errors > 0 {
		warn(fmt.Sprintf("%d media errors", d.Errors))
	}
}

func readSATA(name string) protocol.DiskHealth {
	d := protocol.DiskHealth{Name: name, Type: "sata", Status: protocol.DiskUnknown}
	dev, err := smart.OpenSata("/dev/" + name)
	if err != nil {
		d.Error = explain(err)
		return d
	}
	defer dev.Close()
	// Ask before anything else: reading SMART data can spin a disk up.
	if mode, err := dev.CheckPowerMode(); err == nil && asleep(mode) {
		d.Asleep = true
		return d
	}
	id, err := dev.Identify()
	if err != nil {
		d.Error = "it does not answer SATA commands (a virtual disk, or a USB or RAID adapter that hides them)"
		if errors.Is(err, fs.ErrPermission) {
			d.Error = explain(err)
		}
		return d
	}
	d.Model, d.Serial = clean(id.ModelNumber()), clean(id.SerialNumber())
	page, err := dev.ReadSMARTData()
	if err != nil {
		d.Error = explain(err)
		return d
	}
	limits := map[uint8]uint8{}
	if th, err := dev.ReadSMARTThresholds(); err == nil {
		limits = th.Thresholds
	}
	judgeSATA(page.Attrs, limits, id.RotationRate == 1, &d)
	return d
}

func asleep(m smart.AtaPowerMode) bool {
	s := strings.ToLower(m.String())
	return strings.Contains(s, "standby") || strings.Contains(s, "sleep")
}

// wearAttrs hold an SSD's remaining life as their normalised value, 100 when
// new, by maker: Samsung, Intel, SandForce/Kingston, Crucial/Micron.
var wearAttrs = []uint8{177, 233, 231, 202}

func judgeSATA(attrs map[uint8]smart.AtaSmartAttr, limits map[uint8]uint8, ssd bool, d *protocol.DiskHealth) {
	d.Status = protocol.DiskOK
	warn := func(s string) {
		if d.Status == protocol.DiskOK {
			d.Status = protocol.DiskWarn
		}
		d.Reasons = append(d.Reasons, s)
	}
	ids := make([]uint8, 0, len(attrs))
	for id := range attrs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		a := attrs[id]
		// The disk's own verdict: a value at or below the maker's limit.
		// Bit 0 marks attributes that predict failure; others are age.
		if lim := limits[id]; lim > 0 && a.Current > 0 && a.Current <= lim {
			name := strings.ReplaceAll(a.Name, "_", " ")
			if name == "" {
				name = fmt.Sprintf("attribute %d", id)
			}
			if a.Flags&1 != 0 {
				d.Status = protocol.DiskFailing
				d.Reasons = append(d.Reasons, name+" is past the maker's limit")
			} else {
				warn(name + " is past the maker's limit")
			}
		}
	}
	raw := func(id uint8) uint64 { return attrs[id].ValueRaw & 0xffffffff } // some makers pack more into the upper bytes
	if n := raw(5); n > 0 {
		d.Errors += n
		warn(fmt.Sprintf("%d reallocated sectors", n))
	}
	if n := raw(197); n > 0 {
		d.Errors += n
		warn(fmt.Sprintf("%d sectors waiting to be reallocated", n))
	}
	if n := raw(198); n > 0 {
		d.Errors += n
		warn(fmt.Sprintf("%d sectors that can't be read", n))
	}
	for _, id := range []uint8{194, 190} {
		if a, ok := attrs[id]; ok {
			if t, _, _, _, err := a.ParseAsTemperature(); err == nil && t > 0 && t < 120 {
				v := float64(t)
				d.Temp = &v
				break
			}
		}
	}
	if a, ok := attrs[9]; ok {
		if h, err := a.ParseAsDuration(); err == nil {
			d.PowerOnHours = uint64(h.Hours())
		} else {
			d.PowerOnHours = raw(9)
		}
	}
	if ssd {
		for _, id := range wearAttrs {
			if a, ok := attrs[id]; ok && a.Current <= 100 {
				used := float64(100 - a.Current)
				d.Wear = &used
				if used >= 90 {
					warn(fmt.Sprintf("%.0f%% of its rated life is used", used))
				}
				break
			}
		}
	}
}

func clean(s string) string { return strings.TrimSpace(strings.Trim(s, "\x00")) }
