package api

import (
	"bufio"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/version"
)

// promWriter writes the Prometheus text exposition format (0.0.4). Each
// family's HELP and TYPE lines are written once, before its first sample.
type promWriter struct {
	w    *bufio.Writer
	seen map[string]bool
}

type metricDef struct{ name, typ, help string }

func (p *promWriter) sample(d metricDef, labels []string, v float64) {
	if !p.seen[d.name] {
		p.seen[d.name] = true
		fmt.Fprintf(p.w, "# HELP %s %s\n# TYPE %s %s\n", d.name, d.help, d.name, d.typ)
	}
	p.w.WriteString(d.name)
	if len(labels) > 0 {
		p.w.WriteByte('{')
		for i := 0; i+1 < len(labels); i += 2 {
			if i > 0 {
				p.w.WriteByte(',')
			}
			p.w.WriteString(labels[i])
			p.w.WriteString(`="`)
			p.w.WriteString(promEscape(labels[i+1]))
			p.w.WriteByte('"')
		}
		p.w.WriteByte('}')
	}
	p.w.WriteByte(' ')
	switch {
	case math.IsNaN(v):
		p.w.WriteString("NaN")
	case math.IsInf(v, 1):
		p.w.WriteString("+Inf")
	default:
		p.w.WriteString(fmt.Sprintf("%g", v))
	}
	p.w.WriteByte('\n')
}

var promEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func promEscape(s string) string { return promEscaper.Replace(s) }

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

var (
	mBuild      = metricDef{"mindon_build_info", "gauge", "Mindon hub version."}
	mSysUp      = metricDef{"mindon_system_up", "gauge", "1 when the system's agent is connected."}
	mSysCPU     = metricDef{"mindon_system_cpu_percent", "gauge", "Host CPU use, 0-100."}
	mSysMem     = metricDef{"mindon_system_memory_used_bytes", "gauge", "Host memory in use."}
	mSysMemTot  = metricDef{"mindon_system_memory_total_bytes", "gauge", "Host memory size."}
	mSysSwap    = metricDef{"mindon_system_swap_used_bytes", "gauge", "Swap in use."}
	mSysLoad    = metricDef{"mindon_system_load", "gauge", "Load average."}
	mSysNet     = metricDef{"mindon_system_network_bytes_per_second", "gauge", "Network throughput."}
	mSysDisk    = metricDef{"mindon_system_disk_io_bytes_per_second", "gauge", "Disk throughput."}
	mSysTemp    = metricDef{"mindon_system_temperature_celsius", "gauge", "Hottest sensor."}
	mSysUptime  = metricDef{"mindon_system_uptime_seconds", "gauge", "Seconds since boot."}
	mFSUsed     = metricDef{"mindon_filesystem_used_bytes", "gauge", "Filesystem space in use."}
	mFSSize     = metricDef{"mindon_filesystem_size_bytes", "gauge", "Filesystem size."}
	mCtRunning  = metricDef{"mindon_container_running", "gauge", "1 when the container is running."}
	mCtHealthy  = metricDef{"mindon_container_healthy", "gauge", "1 healthy, 0 unhealthy; absent without a health check."}
	mCtCPU      = metricDef{"mindon_container_cpu_percent", "gauge", "Container CPU use as a share of the host, 0-100."}
	mCtMem      = metricDef{"mindon_container_memory_used_bytes", "gauge", "Container memory in use."}
	mCtMemLimit = metricDef{"mindon_container_memory_limit_bytes", "gauge", "Container memory limit (host memory when unlimited)."}
	mCtRestarts = metricDef{"mindon_container_restarts_total", "counter", "Restarts counted by Docker."}
	mCtNet      = metricDef{"mindon_container_network_bytes_per_second", "gauge", "Container network throughput."}
	mMonUp      = metricDef{"mindon_monitor_up", "gauge", "1 up, 0 down; absent while pending, paused or in maintenance."}
	mMonStatus  = metricDef{"mindon_monitor_status", "gauge", "1 for the monitor's current status."}
	mMonLatency = metricDef{"mindon_monitor_latency_seconds", "gauge", "Latency of the last check."}
	mMonUptime  = metricDef{"mindon_monitor_uptime_ratio", "gauge", "Share of successful checks, 0-1."}
	mMonCert    = metricDef{"mindon_monitor_certificate_expiry_timestamp_seconds", "gauge", "When the TLS certificate or domain expires."}
	mIncidents  = metricDef{"mindon_incidents_open", "gauge", "Open incidents by severity."}
)

// metrics serves Prometheus metrics. It needs an API key (any role) unless
// MINDON_METRICS_PUBLIC is set.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if _, ok := currentUser(r); !ok && !s.Cfg.MetricsPublic {
		w.Header().Set("WWW-Authenticate", `Bearer realm="mindon"`)
		http.Error(w, "send an API key: Authorization: Bearer mdk_…", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	systems, err := s.Store.Systems(ctx)
	if err != nil {
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}
	monitors, err := s.Store.Monitors(ctx)
	if err != nil {
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}
	stats, _ := s.Store.MonitorStats(ctx, time.Now())
	open, _ := s.Store.OpenIncidents(ctx)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	p := &promWriter{w: bufio.NewWriter(w), seen: map[string]bool{}}
	defer p.w.Flush()

	p.sample(mBuild, []string{"version", version.Version}, 1)
	sort.Slice(systems, func(i, j int) bool { return systems[i].Name < systems[j].Name })
	for _, sys := range systems {
		l := []string{"system", sys.ID, "name", sys.Name}
		p.sample(mSysUp, l, b2f(sys.Status == "online"))
		if s.Ingest == nil {
			continue
		}
		snap := s.Ingest.Snapshot(sys.ID)
		if h := snap.Host; h != nil && sys.Status == "online" {
			p.sample(mSysCPU, l, h.CPU)
			p.sample(mSysMem, l, float64(h.MemUsed))
			p.sample(mSysMemTot, l, float64(h.MemTotal))
			p.sample(mSysSwap, l, float64(h.SwapUsed))
			p.sample(mSysLoad, append(l, "period", "1m"), h.Load1)
			p.sample(mSysLoad, append(l, "period", "5m"), h.Load5)
			p.sample(mSysLoad, append(l, "period", "15m"), h.Load15)
			p.sample(mSysNet, append(l, "direction", "receive"), h.NetRx)
			p.sample(mSysNet, append(l, "direction", "transmit"), h.NetTx)
			p.sample(mSysDisk, append(l, "direction", "read"), h.DiskRead)
			p.sample(mSysDisk, append(l, "direction", "write"), h.DiskWrite)
			if h.TempMax != nil {
				p.sample(mSysTemp, l, *h.TempMax)
			}
			p.sample(mSysUptime, l, float64(h.Uptime))
			for _, d := range h.Disks {
				dl := append(l, "mount", d.Mount, "device", d.Device)
				p.sample(mFSUsed, dl, float64(d.Used))
				p.sample(mFSSize, dl, float64(d.Total))
			}
		}
		for _, c := range snap.Containers {
			cl := append(l, "container", c.Name, "image", c.Image)
			p.sample(mCtRunning, cl, b2f(c.State == "running"))
			if c.Health == "healthy" || c.Health == "unhealthy" {
				p.sample(mCtHealthy, cl, b2f(c.Health == "healthy"))
			}
			p.sample(mCtRestarts, cl, float64(c.RestartCount))
			if c.State == "running" {
				p.sample(mCtCPU, cl, c.CPU)
				p.sample(mCtMem, cl, float64(c.Mem))
				p.sample(mCtMemLimit, cl, float64(c.MemLimit))
				p.sample(mCtNet, append(cl, "direction", "receive"), c.NetRx)
				p.sample(mCtNet, append(cl, "direction", "transmit"), c.NetTx)
			}
		}
	}
	for _, m := range monitors {
		l := []string{"monitor", fmt.Sprint(m.ID), "name", m.Name, "type", m.Type, "group", m.Group}
		switch m.Status {
		case store.MonitorUp, store.MonitorDown:
			p.sample(mMonUp, l, b2f(m.Status == store.MonitorUp))
		}
		for _, st := range []string{store.MonitorUp, store.MonitorDown, store.MonitorPending, store.MonitorMaintenance, store.MonitorPaused} {
			p.sample(mMonStatus, append(l, "status", st), b2f(m.Status == st))
		}
		if m.LastLatencyMS != nil {
			p.sample(mMonLatency, l, *m.LastLatencyMS/1000)
		}
		st := stats[m.ID]
		if st.Uptime24h != nil {
			p.sample(mMonUptime, append(l, "window", "24h"), *st.Uptime24h/100)
		}
		if st.Uptime30d != nil {
			p.sample(mMonUptime, append(l, "window", "30d"), *st.Uptime30d/100)
		}
		if m.CertExpiresAt > 0 {
			p.sample(mMonCert, l, float64(m.CertExpiresAt/1000))
		}
	}
	bySev := map[string]int{"critical": 0, "warning": 0}
	for _, in := range open {
		bySev[in.Severity]++
	}
	for _, sev := range []string{"critical", "warning"} {
		p.sample(mIncidents, []string{"severity", sev}, float64(bySev[sev]))
	}
}
