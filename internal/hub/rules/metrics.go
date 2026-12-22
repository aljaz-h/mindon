// Package rules evaluates threshold rules ("memory above 90% for 5m") over
// the live snapshots and monitor state, and reports conditions that start
// and end to the incident manager.
package rules

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/ingest"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/protocol"
)

// Metric is something a rule can watch.
type Metric struct {
	Scope  string `json:"scope"`
	Name   string `json:"name"`
	Label  string `json:"label"`
	Unit   string `json:"unit"`
	Binary bool   `json:"binary"` // a yes/no condition: threshold and operator are ignored
}

// Metrics lists what rules can watch, per scope.
var Metrics = []Metric{
	{Scope: "system", Name: "cpu", Label: "CPU", Unit: "%"},
	{Scope: "system", Name: "memory", Label: "Memory", Unit: "%"},
	{Scope: "system", Name: "disk", Label: "Disk (fullest mount)", Unit: "%"},
	{Scope: "system", Name: "temperature", Label: "Temperature", Unit: "°C"},
	{Scope: "system", Name: "gpu_temperature", Label: "GPU temperature", Unit: "°C"},
	{Scope: "system", Name: "gpu_memory", Label: "GPU memory (fullest card)", Unit: "%"},
	{Scope: "system", Name: "disk_health", Label: "Disk failing or wearing out", Binary: true},
	{Scope: "system", Name: "offline", Label: "Server offline", Binary: true},
	{Scope: "container", Name: "cpu", Label: "CPU", Unit: "%"},
	{Scope: "container", Name: "memory", Label: "Memory (of its limit)", Unit: "%"},
	{Scope: "container", Name: "stopped", Label: "Crashed (exited with an error)", Binary: true},
	{Scope: "container", Name: "restarting", Label: "Restart loop", Binary: true},
	{Scope: "container", Name: "unhealthy", Label: "Health check failing", Binary: true},
	{Scope: "monitor", Name: "latency", Label: "Response time", Unit: "ms"},
	{Scope: "monitor", Name: "cert_days", Label: "Certificate days left", Unit: "days"},
}

// FindMetric looks up a metric.
func FindMetric(scope, name string) (Metric, bool) {
	for _, m := range Metrics {
		if m.Scope == scope && m.Name == name {
			return m, true
		}
	}
	return Metric{}, false
}

// Validate checks a rule before it is saved.
func Validate(r *store.AlertRule) error {
	r.Name = strings.TrimSpace(r.Name)
	m, ok := FindMetric(r.Scope, r.Metric)
	if !ok {
		return fmt.Errorf("unknown metric %q for %s rules", r.Metric, r.Scope)
	}
	if r.Name == "" {
		r.Name = m.Label
	}
	if r.Operator != ">" && r.Operator != "<" {
		r.Operator = ">"
	}
	if r.Severity != "warn" && r.Severity != "bad" {
		r.Severity = "warn"
	}
	if r.ForSec < 0 || r.ForSec > 86400 {
		return fmt.Errorf("\"for\" must be between 0 and 24h")
	}
	if math.IsNaN(r.Threshold) || math.IsInf(r.Threshold, 0) {
		return fmt.Errorf("invalid threshold")
	}
	switch r.Scope {
	case "system":
		r.ContainerName, r.MonitorID = "", 0
	case "container":
		r.MonitorID = 0
	case "monitor":
		r.SystemID, r.ContainerName = "", ""
	}
	return nil
}

// reading is one evaluation of a rule on a subject.
type reading struct {
	known bool     // false: no fresh data, keep whatever state we had
	value *float64 // nil for binary conditions
	cond  bool
	what  string // "Memory on nas-01 at 97%"
	back  string // "Memory on nas-01 back to 60%"
}

func val(v float64) *float64 { return &v }

func compare(op string, v, threshold float64) bool {
	if op == "<" {
		return v < threshold
	}
	return v > threshold
}

const stale = 2 * time.Minute

// systemReading evaluates a system rule on one snapshot.
func systemReading(r store.AlertRule, sys store.System, snap ingest.Snapshot, online bool, now time.Time) reading {
	if r.Metric == "offline" {
		off := !online && sys.Status == "offline"
		return reading{known: true, cond: off, what: sys.Name + " is offline", back: sys.Name + " is back online"}
	}
	h := snap.Host
	if !online || h == nil || now.Sub(time.UnixMilli(snap.HostTS)) > stale {
		return reading{}
	}
	if r.Metric == "disk_health" {
		return diskHealthReading(sys.Name, h.DiskHealth)
	}
	var v float64
	label, unit, where := "", "%", ""
	switch r.Metric {
	case "cpu":
		v, label = h.CPU, "CPU"
	case "memory":
		if h.MemTotal == 0 {
			return reading{}
		}
		v, label = float64(h.MemUsed)/float64(h.MemTotal)*100, "Memory"
	case "disk":
		for _, d := range h.Disks {
			if d.Total == 0 {
				continue
			}
			if p := float64(d.Used) / float64(d.Total) * 100; p > v {
				v, where = p, " ("+d.Mount+")"
			}
		}
		label = "Disk"
	case "temperature":
		if h.TempMax == nil {
			return reading{}
		}
		v, label, unit = *h.TempMax, "Temperature", "°C"
	case "gpu_temperature", "gpu_memory":
		found := false
		label = "GPU memory"
		if r.Metric == "gpu_temperature" {
			label, unit = "GPU temperature", "°C"
		}
		for _, g := range h.GPUs {
			p := 0.0
			switch {
			case r.Metric == "gpu_temperature" && g.Temp != nil:
				p = *g.Temp
			case r.Metric == "gpu_memory" && g.MemTotal > 0:
				p = float64(g.MemUsed) / float64(g.MemTotal) * 100
			default:
				continue
			}
			if !found || p > v {
				v, where, found = p, " ("+g.Name+")", true
			}
		}
		if !found {
			return reading{}
		}
	default:
		return reading{}
	}
	return reading{known: true, value: val(v), cond: compare(r.Operator, v, r.Threshold),
		what: fmt.Sprintf("%s on %s%s at %.0f%s", label, sys.Name, where, v, unit),
		back: fmt.Sprintf("%s on %s%s back to %.0f%s", label, sys.Name, where, v, unit)}
}

// diskHealthReading fires while any drive is failing or wearing out. Drives
// that can't be read say nothing either way.
func diskHealthReading(system string, disks []protocol.DiskHealth) reading {
	known := false
	var bad []string
	for _, d := range disks {
		switch d.Status {
		case protocol.DiskOK:
			known = true
		case protocol.DiskWarn, protocol.DiskFailing:
			known = true
			name := d.Name
			if d.Model != "" {
				name += " (" + d.Model + ")"
			}
			verb := " is wearing out: "
			if d.Status == protocol.DiskFailing {
				verb = " is failing: "
			}
			bad = append(bad, name+verb+strings.Join(d.Reasons, ", "))
		}
	}
	return reading{known: known, cond: len(bad) > 0, what: "Disk on " + system + ": " + strings.Join(bad, "; "), back: "Disks on " + system + " are healthy"}
}

// containerReading evaluates a container rule. ranBefore says the engine
// saw the container running since the hub started (so an old exited
// container doesn't count as a fresh crash).
func containerReading(r store.AlertRule, c ingest.LiveContainer, hostMem uint64, ranBefore bool) reading {
	n := c.Name
	switch r.Metric {
	case "cpu":
		return reading{known: true, value: val(c.CPU), cond: c.State == "running" && compare(r.Operator, c.CPU, r.Threshold),
			what: fmt.Sprintf("CPU of %s at %.0f%%", n, c.CPU), back: fmt.Sprintf("CPU of %s back to %.0f%%", n, c.CPU)}
	case "memory":
		// Docker reports the host's memory as the limit when there is none.
		if c.State != "running" || c.MemLimit == 0 || (hostMem > 0 && c.MemLimit >= hostMem) {
			return reading{known: c.State != "running", cond: false, back: n + " memory is normal"}
		}
		p := float64(c.Mem) / float64(c.MemLimit) * 100
		return reading{known: true, value: val(p), cond: compare(r.Operator, p, r.Threshold),
			what: fmt.Sprintf("Memory of %s at %.0f%% of its limit", n, p), back: fmt.Sprintf("Memory of %s back to %.0f%% of its limit", n, p)}
	case "stopped":
		code, ok := ExitCode(c.Status)
		crashed := (c.State == "exited" || c.State == "dead") && ok && code != 0 && code != 143 && code != 130
		if c.State == "dead" && !ok {
			crashed = true
		}
		what := fmt.Sprintf("%s crashed (exit code %d)", n, code)
		if code == 137 {
			what = fmt.Sprintf("%s was killed (exit code 137)", n)
		}
		return reading{known: true, value: val(float64(code)), cond: crashed && ranBefore, what: what, back: n + " is running again"}
	case "restarting":
		loop := ingest.CrashLooping(c.ContainerStat)
		return reading{known: true, value: val(float64(c.RestartCount)), cond: loop,
			what: fmt.Sprintf("%s is restarting repeatedly (%d restarts)", n, c.RestartCount), back: n + " stopped restarting"}
	case "unhealthy":
		return reading{known: true, cond: c.State == "running" && c.Health == "unhealthy", what: n + " health check is failing", back: n + " is healthy again"}
	}
	return reading{}
}

// ExitCode reads Docker's "Exited (137) 5 seconds ago".
func ExitCode(status string) (int, bool) {
	if !strings.HasPrefix(status, "Exited (") {
		return 0, false
	}
	rest := status[len("Exited ("):]
	end := strings.IndexByte(rest, ')')
	if end < 0 {
		return 0, false
	}
	var n int
	if _, err := fmt.Sscanf(rest[:end], "%d", &n); err != nil {
		return 0, false
	}
	return n, true
}

// monitorReading evaluates a monitor rule.
func monitorReading(r store.AlertRule, m store.Monitor, now time.Time) reading {
	if !m.Enabled {
		return reading{known: true}
	}
	switch r.Metric {
	case "latency":
		if m.Status != store.MonitorUp || m.LastLatencyMS == nil {
			return reading{}
		}
		v := *m.LastLatencyMS
		return reading{known: true, value: val(v), cond: compare(r.Operator, v, r.Threshold),
			what: fmt.Sprintf("%s responds in %.0f ms", m.Name, v), back: fmt.Sprintf("%s responds in %.0f ms again", m.Name, v)}
	case "cert_days":
		if m.CertExpiresAt == 0 {
			return reading{}
		}
		d := math.Floor(time.UnixMilli(m.CertExpiresAt).Sub(now).Hours() / 24)
		return reading{known: true, value: val(d), cond: compare(r.Operator, d, r.Threshold),
			what: fmt.Sprintf("Certificate of %s expires in %.0f days", m.Name, d), back: fmt.Sprintf("Certificate of %s renewed (%.0f days left)", m.Name, d)}
	}
	return reading{}
}

// Defaults are the rules a new install starts with.
func Defaults() []store.AlertRule {
	return []store.AlertRule{
		{Name: "Server offline", Scope: "system", Metric: "offline", Operator: ">", ForSec: 120, Severity: "bad", Enabled: true, Builtin: "system_offline"},
		{Name: "Host memory high", Scope: "system", Metric: "memory", Operator: ">", Threshold: 95, ForSec: 300, Severity: "warn", Enabled: true, Builtin: "host_memory"},
		{Name: "Disk almost full", Scope: "system", Metric: "disk", Operator: ">", Threshold: 90, ForSec: 600, Severity: "warn", Enabled: true, Builtin: "host_disk"},
		{Name: "Disk failing or wearing out", Scope: "system", Metric: "disk_health", Operator: ">", Severity: "bad", Enabled: true, Builtin: "disk_health"},
		{Name: "Container crashed", Scope: "container", Metric: "stopped", Operator: ">", ForSec: 0, Severity: "bad", Enabled: true, Builtin: "container_crashed"},
		{Name: "Container restart loop", Scope: "container", Metric: "restarting", Operator: ">", ForSec: 60, Severity: "warn", Enabled: true, Builtin: "container_restarting"},
		{Name: "Container memory near limit", Scope: "container", Metric: "memory", Operator: ">", Threshold: 90, ForSec: 120, Severity: "warn", Enabled: true, Builtin: "container_memory"},
		{Name: "Container unhealthy", Scope: "container", Metric: "unhealthy", Operator: ">", ForSec: 120, Severity: "warn", Enabled: true, Builtin: "container_unhealthy"},
	}
}
