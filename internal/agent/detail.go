package agent

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"

	"github.com/aljaz-h/mindon/internal/dockerapi"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// detailState keeps the previous counters behind the detail series.
type detailState struct {
	at    time.Time
	cpu   cpu.TimesStat
	cores []cpu.TimesStat
	disks map[string]disk.IOCountersStat
	nets  map[string][2]uint64
}

// dockerDiskCache refreshes Docker's disk use in the background: /system/df
// can take seconds on a busy host, so it never runs inside a sample.
type dockerDiskCache struct {
	mu      sync.Mutex
	last    *protocol.DockerDisk
	running bool
	tried   time.Time
}

const dockerDiskEvery = 15 * time.Minute

// collectDetail returns the finer series for the detail charts. Rates need
// two samples, so the first call returns only totals and filesystems.
func (c *Collector) collectDetail(ctx context.Context, now time.Time, disks []protocol.DiskUsage) map[string]float64 {
	out := map[string]float64{}
	prev := c.detail
	cur := detailState{at: now, disks: map[string]disk.IOCountersStat{}, nets: map[string][2]uint64{}}
	secs := 0.0
	if !prev.at.IsZero() {
		secs = now.Sub(prev.at).Seconds()
	}

	if t, err := cpu.TimesWithContext(ctx, false); err == nil && len(t) > 0 {
		cur.cpu = t[0]
		if secs > 0 {
			cpuStates(prev.cpu, cur.cpu, out)
		}
	}
	if t, err := cpu.TimesWithContext(ctx, true); err == nil {
		cur.cores = t
		if secs > 0 && len(prev.cores) == len(t) {
			for i := range t {
				if p, ok := busyPct(prev.cores[i], t[i]); ok {
					out["core|"+strconv.Itoa(i)] = p
				}
			}
		}
	}
	if counters, err := disk.IOCountersWithContext(ctx); err == nil {
		for name, ctr := range counters {
			if !wholeDisk(name) {
				continue
			}
			cur.disks[name] = ctr
			if p, ok := prev.disks[name]; ok && secs > 0 {
				diskDetail(name, p, ctr, secs, out)
			}
		}
	}
	for name, v := range netByIface() {
		cur.nets[name] = v
		out["net|"+name+"|rxTotal"] = float64(v[0])
		out["net|"+name+"|txTotal"] = float64(v[1])
		if p, ok := prev.nets[name]; ok && secs > 0 {
			out["net|"+name+"|rx"] = rate(p[0], v[0], secs)
			out["net|"+name+"|tx"] = rate(p[1], v[1], secs)
		}
	}
	for _, d := range disks {
		out["fs|"+d.Mount+"|used"] = float64(d.Used)
		out["fs|"+d.Mount+"|total"] = float64(d.Total)
	}
	c.detail = cur
	return out
}

// cpuStates splits CPU time into states, in percent of all time. Guest time
// is already part of user and nice time in /proc/stat, so it is moved out
// into "other" rather than counted twice.
func cpuStates(a, b cpu.TimesStat, out map[string]float64) {
	d := func(x, y float64) float64 { return max(0, y-x) }
	guest := d(a.Guest, b.Guest)
	guestNice := d(a.GuestNice, b.GuestNice)
	states := map[string]float64{
		"user":    max(0, d(a.User, b.User)-guest),
		"nice":    max(0, d(a.Nice, b.Nice)-guestNice),
		"system":  d(a.System, b.System),
		"idle":    d(a.Idle, b.Idle),
		"iowait":  d(a.Iowait, b.Iowait),
		"irq":     d(a.Irq, b.Irq),
		"softirq": d(a.Softirq, b.Softirq),
		"steal":   d(a.Steal, b.Steal),
		"other":   guest + guestNice,
	}
	total := 0.0
	for _, v := range states {
		total += v
	}
	if total <= 0 {
		return
	}
	for k, v := range states {
		out["cpu|"+k] = v / total * 100
	}
}

func busyPct(a, b cpu.TimesStat) (float64, bool) {
	total := func(t cpu.TimesStat) float64 {
		return t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
	}
	dt := total(b) - total(a)
	if dt <= 0 {
		return 0, false
	}
	idle := (b.Idle + b.Iowait) - (a.Idle + a.Iowait)
	return clampPct((dt - idle) / dt * 100), true
}

// diskDetail turns two readings of one disk's counters into throughput,
// utilisation (time busy), time spent reading and writing (can pass 100%
// with parallel requests), average queue depth and average wait per request.
func diskDetail(name string, a, b disk.IOCountersStat, secs float64, out map[string]float64) {
	ms := secs * 1000
	k := "disk|" + name + "|"
	out[k+"read"] = rate(a.ReadBytes, b.ReadBytes, secs)
	out[k+"write"] = rate(a.WriteBytes, b.WriteBytes, secs)
	out[k+"util"] = clampPct(float64(sub(a.IoTime, b.IoTime)) / ms * 100)
	out[k+"rtime"] = float64(sub(a.ReadTime, b.ReadTime)) / ms * 100
	out[k+"wtime"] = float64(sub(a.WriteTime, b.WriteTime)) / ms * 100
	out[k+"queue"] = float64(sub(a.WeightedIO, b.WeightedIO)) / ms
	ops := sub(a.ReadCount, b.ReadCount) + sub(a.WriteCount, b.WriteCount)
	if ops > 0 {
		out[k+"await"] = float64(sub(a.ReadTime, b.ReadTime)+sub(a.WriteTime, b.WriteTime)) / float64(ops)
	} else {
		out[k+"await"] = 0
	}
}

func sub(a, b uint64) uint64 {
	if b < a {
		return 0
	}
	return b - a
}

// wholeDisk reports whether a block device is a disk rather than a
// partition or a loop, RAM or zram device.
func wholeDisk(name string) bool {
	if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") {
		return false
	}
	_, err := os.Stat(filepath.Join(hostSys(), "block", name))
	return err == nil
}

// netByIface reads received and sent byte counters per physical interface.
func netByIface() map[string][2]uint64 {
	f, err := os.Open(filepath.Join(hostProc(), "1", "net", "dev"))
	if err != nil {
		f, err = os.Open(filepath.Join(hostProc(), "net", "dev"))
		if err != nil {
			return nil
		}
	}
	defer f.Close()
	return parseNetDevByIface(f)
}

func parseNetDevByIface(r io.Reader) map[string][2]uint64 {
	out := map[string][2]uint64{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if skipIface(name) || len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		out[name] = [2]uint64{rx, tx}
	}
	return out
}

// dockerDisk returns the latest known Docker disk use, starting a refresh in
// the background when it is older than dockerDiskEvery.
func (c *Collector) dockerDisk() *protocol.DockerDisk {
	if c.docker == nil {
		return nil
	}
	dc := &c.dockerDF
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if !dc.running && time.Since(dc.tried) > dockerDiskEvery {
		dc.running, dc.tried = true, time.Now()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			du, err := c.docker.DiskUsage(ctx)
			dc.mu.Lock()
			defer dc.mu.Unlock()
			dc.running = false
			if err != nil {
				c.log.Debug("docker disk usage failed", "err", err)
				return
			}
			d := summarizeDockerDisk(du)
			d.At = time.Now().UnixMilli()
			dc.last = &d
		}()
	}
	return dc.last
}

// summarizeDockerDisk adds up what `docker system df` would show. An image
// counts as reclaimable when no container uses it; its layers shared with
// other images are not freed, so only its own part counts.
func summarizeDockerDisk(du dockerapi.DiskUsage) protocol.DockerDisk {
	var d protocol.DockerDisk
	for _, im := range du.Images {
		d.Images += im.Size
		if im.Containers == 0 {
			d.ImagesReclaimable += max(0, im.Size-max(0, im.SharedSize))
		}
	}
	if du.LayersSize > 0 {
		d.Images = du.LayersSize
	}
	for _, ct := range du.Containers {
		d.Containers += ct.SizeRw
	}
	for _, bc := range du.BuildCache {
		d.BuildCache += bc.Size
		if !bc.InUse && !bc.Shared {
			d.BuildCacheReclaimable += bc.Size
		}
	}
	return d
}
