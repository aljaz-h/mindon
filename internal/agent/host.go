package agent

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/sensors"

	"github.com/aljaz-h/mindon/internal/protocol"
)

// hostState keeps the previous counters needed to turn totals into rates.
type hostState struct {
	cpuBusy, cpuTotal float64
	diskR, diskW      uint64
	netRx, netTx      uint64
	at                time.Time
}

// hostProc returns the procfs root, honouring HOST_PROC for containers.
func hostProc() string {
	if p := os.Getenv("HOST_PROC"); p != "" {
		return p
	}
	return "/proc"
}

func hostSys() string {
	if p := os.Getenv("HOST_SYS"); p != "" {
		return p
	}
	return "/sys"
}

// inContainer reports whether we read host metrics through mounted paths.
func inContainer() bool {
	return os.Getenv("HOST_PROC") != ""
}

func (c *Collector) collectHost(ctx context.Context) protocol.HostMetrics {
	var m protocol.HostMetrics
	now := time.Now()
	prev := c.host
	cur := hostState{at: now}

	if times, err := cpu.TimesWithContext(ctx, false); err == nil && len(times) > 0 {
		t := times[0]
		idle := t.Idle + t.Iowait
		total := t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
		cur.cpuBusy, cur.cpuTotal = total-idle, total
		if prev.cpuTotal > 0 && cur.cpuTotal > prev.cpuTotal {
			m.CPU = clampPct((cur.cpuBusy - prev.cpuBusy) / (cur.cpuTotal - prev.cpuTotal) * 100)
		}
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		m.MemTotal = vm.Total
		m.MemUsed = vm.Total - vm.Available
		if vm.Available > vm.Free {
			m.MemCache = vm.Available - vm.Free
		}
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil {
		m.SwapTotal, m.SwapUsed = sw.Total, sw.Used
	}
	if l, err := load.AvgWithContext(ctx); err == nil {
		m.Load1, m.Load5, m.Load15 = l.Load1, l.Load5, l.Load15
	}
	if up, err := host.UptimeWithContext(ctx); err == nil {
		m.Uptime = up
	}

	cur.diskR, cur.diskW = diskIOTotals(ctx)
	cur.netRx, cur.netTx = netTotals()
	if !prev.at.IsZero() {
		secs := now.Sub(prev.at).Seconds()
		m.DiskRead = rate(prev.diskR, cur.diskR, secs)
		m.DiskWrite = rate(prev.diskW, cur.diskW, secs)
		m.NetRx = rate(prev.netRx, cur.netRx, secs)
		m.NetTx = rate(prev.netTx, cur.netTx, secs)
	}
	c.host = cur

	m.TempMax = maxTemp(ctx)
	m.Disks = diskUsage(ctx)
	m.Detail = c.collectDetail(ctx, now, m.Disks)
	m.Docker = c.dockerDisk()
	m.GPUs = c.gpus()
	gpuDetail(m.GPUs, m.Detail)
	m.DiskHealth = c.diskHealth()
	return m
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// rate turns two cumulative counters into a per-second rate. Counter resets
// (reboots, interface removal) produce zero instead of a huge negative value.
func rate(prev, cur uint64, secs float64) float64 {
	if secs <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / secs
}

// diskIOTotals sums read and written bytes over whole disks (not partitions).
func diskIOTotals(ctx context.Context) (r, w uint64) {
	counters, err := disk.IOCountersWithContext(ctx)
	if err != nil {
		return 0, 0
	}
	for name, ctr := range counters {
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") {
			continue
		}
		if _, err := os.Stat(filepath.Join(hostSys(), "block", name)); err != nil {
			continue // a partition or virtual device: counted through its disk
		}
		r += ctr.ReadBytes
		w += ctr.WriteBytes
	}
	return r, w
}

var skipIfacePrefixes = []string{"lo", "veth", "docker", "br-", "virbr", "cni", "flannel", "cali", "vxlan", "podman"}

// netTotals reads /proc/1/net/dev so that, inside a container with the host
// procfs mounted, we see the host network namespace rather than our own.
func netTotals() (rx, tx uint64) {
	f, err := os.Open(filepath.Join(hostProc(), "1", "net", "dev"))
	if err != nil {
		f, err = os.Open(filepath.Join(hostProc(), "net", "dev"))
		if err != nil {
			return 0, 0
		}
	}
	defer f.Close()
	return parseNetDev(f)
}

func parseNetDev(r interface{ Read([]byte) (int, error) }) (rx, tx uint64) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if skipIface(name) {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx
}

func skipIface(name string) bool {
	for _, p := range skipIfacePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func maxTemp(ctx context.Context) *float64 {
	temps, err := sensors.TemperaturesWithContext(ctx)
	if len(temps) == 0 && err != nil {
		return nil
	}
	var best float64
	found := false
	for _, t := range temps {
		if t.Temperature <= 0 || t.Temperature > 150 {
			continue
		}
		if !found || t.Temperature > best {
			best, found = t.Temperature, true
		}
	}
	if !found {
		return nil
	}
	return &best
}

var realFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true,
	"f2fs": true, "vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "fuseblk": true,
	"apfs": true, "hfs": true, "jfs": true, "reiserfs": true, "bcachefs": true,
}

// diskUsage reports real filesystems, one entry per device. Inside a container
// host mount points are reached through HOST_ROOT (e.g. /hostfs) when it is
// mounted; otherwise only "/" is reported, which shares the host's root disk.
func diskUsage(ctx context.Context) []protocol.DiskUsage {
	root := os.Getenv("HOST_ROOT")
	var out []protocol.DiskUsage
	seen := map[string]bool{}
	if parts, err := disk.PartitionsWithContext(ctx, false); err == nil {
		for _, p := range parts {
			if !realFS[p.Fstype] || seen[p.Device] {
				continue
			}
			path := p.Mountpoint
			if inContainer() {
				if root == "" {
					continue
				}
				path = filepath.Join(root, p.Mountpoint)
			}
			u, err := disk.UsageWithContext(ctx, path)
			if err != nil || u.Total == 0 {
				continue
			}
			seen[p.Device] = true
			out = append(out, protocol.DiskUsage{Device: p.Device, Mount: p.Mountpoint, FSType: p.Fstype, Total: u.Total, Used: u.Used})
		}
	}
	if len(out) == 0 {
		if u, err := disk.UsageWithContext(ctx, "/"); err == nil && u.Total > 0 {
			out = append(out, protocol.DiskUsage{Device: "root", Mount: "/", FSType: u.Fstype, Total: u.Total, Used: u.Used})
		}
	}
	return out
}

// systemInfo describes this machine. Inside a container the Docker daemon
// knows the host's real name and OS better than our own /etc does.
func (c *Collector) systemInfo(ctx context.Context) protocol.SystemInfo {
	info := protocol.SystemInfo{Arch: runtime.GOARCH, Cores: runtime.NumCPU()}
	if hi, err := host.InfoWithContext(ctx); err == nil {
		info.Hostname = hi.Hostname
		info.OS = strings.TrimSpace(titleOS(hi.Platform) + " " + hi.PlatformVersion)
		info.Kernel = hi.KernelVersion
		info.BootTime = int64(hi.BootTime)
	}
	if cis, err := cpu.InfoWithContext(ctx); err == nil && len(cis) > 0 {
		info.CPUModel = strings.TrimSpace(cis[0].ModelName)
	}
	if n, err := cpu.CountsWithContext(ctx, true); err == nil && n > 0 {
		info.Cores = n
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		info.RAMBytes = vm.Total
	}
	if c.docker != nil {
		if di, err := c.docker.Info(ctx); err == nil {
			info.HasDocker = true
			info.DockerVersion = di.ServerVersion
			if inContainer() || info.Hostname == "" {
				info.Hostname = di.Name
				info.OS = di.OperatingSystem
				info.Kernel = di.KernelVersion
			}
		}
	}
	if n := os.Getenv("MINDON_HOSTNAME"); n != "" {
		info.Hostname = n
	}
	info.IP = primaryIP()
	return info
}

func titleOS(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// primaryIP returns the address used for outgoing traffic. Dialing UDP sends
// no packets; without a route it falls back to the first private address.
func primaryIP() string {
	if conn, err := net.Dial("udp", "192.0.2.1:9"); err == nil {
		defer conn.Close()
		if a, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			return a.IP.String()
		}
	}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || skipIface(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLoopback() {
				return ipn.IP.String()
			}
		}
	}
	return ""
}
