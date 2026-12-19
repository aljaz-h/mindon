package incidents

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/logparse"
)

// LogEntry is one container log line handed to the correlator.
type LogEntry struct {
	TS     int64
	Stream string
	Level  string
	Msg    string
}

// LogSource fetches a container's log lines in [from, to] (unix ms).
type LogSource func(ctx context.Context, systemID string, containerID int64, from, to int64) ([]LogEntry, error)

// Correlator collects what happened around an incident: metric threshold
// crossings, container events, error log lines, failed checks and other
// alerts, from Before the start until now (or the end).
type Correlator struct {
	st *store.Store
	// Logs fetches log lines; nil skips logs.
	Logs   LogSource
	Before time.Duration
	Now    func() time.Time
}

// NewCorrelator creates a correlator with a 15-minute look-back.
func NewCorrelator(st *store.Store, logs LogSource) *Correlator {
	return &Correlator{st: st, Logs: logs, Before: 15 * time.Minute, Now: time.Now}
}

// Cause is a likely cause with the evidence behind it.
type Cause struct {
	Title    string
	Detail   string
	Evidence []string
}

// Result is one correlation run.
type Result struct {
	Events  []store.IncidentEvent // kinds start with store.CorrelatedPrefix
	Cause   Cause
	Summary string // "affects 1 monitor, 1 container, 1 host"
}

type containerRef struct {
	SystemID, Name string
	ID             int64
}

// facts are what the cause rules look at.
type facts struct {
	window        [2]int64
	oom           map[string]int64 // container -> ts
	exitCodes     map[string]int   // last non-zero exit code per container
	restartedLate map[string]bool  // started again after its last die
	memPeak       map[string]float64
	memLimit      map[string]float64
	hostMemPeak   map[string]float64
	diskPeak      map[string]float64
	hostOffline   map[string]bool
	checkErrors   []string
	logErrors     map[string]string // container -> last error line
	stopped       map[string]bool   // container state is exited now
	updated       map[string]string // container -> "image updated" event text
	sysNames      map[string]string
}

// Run correlates one incident.
func (c *Correlator) Run(ctx context.Context, inc store.Incident) (Result, error) {
	var res Result
	from := inc.StartedAt - c.Before.Milliseconds()
	to := c.Now().UnixMilli()
	if inc.ResolvedAt > 0 {
		to = inc.ResolvedAt + time.Minute.Milliseconds()
	}
	alerts, err := c.st.IncidentAlerts(ctx, inc.ID)
	if err != nil {
		return res, err
	}
	systems, containers, monitors := c.scope(ctx, inc, alerts)
	f := &facts{window: [2]int64{from, to}, oom: map[string]int64{}, exitCodes: map[string]int{}, restartedLate: map[string]bool{},
		memPeak: map[string]float64{}, memLimit: map[string]float64{}, hostMemPeak: map[string]float64{}, diskPeak: map[string]float64{},
		hostOffline: map[string]bool{}, logErrors: map[string]string{}, stopped: map[string]bool{}, updated: map[string]string{}, sysNames: map[string]string{}}
	for _, id := range systems {
		f.sysNames[id] = id
		if sys, err := c.st.System(ctx, id); err == nil && sys.Name != "" {
			f.sysNames[id] = sys.Name
		}
	}

	var evs []store.IncidentEvent
	for _, id := range systems {
		evs = append(evs, c.hostMetrics(ctx, id, f)...)
	}
	// Container events first: an OOM kill changes what counts as a climb.
	evs = append(evs, c.dockerEvents(ctx, systems, containers, f)...)
	for _, ct := range containers {
		evs = append(evs, c.containerMetrics(ctx, ct, f)...)
	}
	for _, ct := range containers {
		evs = append(evs, c.logs(ctx, ct, f)...)
	}
	for _, id := range monitors {
		evs = append(evs, c.checks(ctx, id, f)...)
	}
	evs = append(evs, c.otherAlerts(ctx, inc, systems, monitors)...)
	slices.SortStableFunc(evs, func(a, b store.IncidentEvent) int { return int(a.TS - b.TS) })
	res.Events = evs
	res.Cause = likelyCause(f, containers, systems)
	res.Summary = summary(len(monitors), len(containers), len(systems))
	return res, nil
}

// scope lists the hosts, containers and monitors an incident touches.
func (c *Correlator) scope(ctx context.Context, inc store.Incident, alerts []store.Alert) ([]string, []containerRef, []int64) {
	var systems []string
	var containers []containerRef
	var monitors []int64
	addSys := func(id string) {
		if id != "" && !slices.Contains(systems, id) {
			systems = append(systems, id)
		}
	}
	addCt := func(sys, name string) {
		if sys == "" || name == "" {
			return
		}
		for _, x := range containers {
			if x.SystemID == sys && x.Name == name {
				return
			}
		}
		containers = append(containers, containerRef{SystemID: sys, Name: name, ID: c.st.ContainerIDByName(ctx, sys, name)})
	}
	addMon := func(id int64) {
		if id == 0 || slices.Contains(monitors, id) {
			return
		}
		monitors = append(monitors, id)
		if m, err := c.st.Monitor(ctx, id); err == nil {
			addSys(m.SystemID)
			addCt(m.SystemID, m.ContainerName)
		}
	}
	addMon(inc.RootMonitorID)
	addSys(inc.SystemID)
	addCt(inc.SystemID, inc.ContainerName)
	for _, a := range alerts {
		addMon(a.MonitorID)
		addSys(a.SystemID)
		addCt(a.SystemID, a.ContainerName)
	}
	return systems, containers, monitors
}

func ref(kv ...any) string {
	var b strings.Builder
	b.WriteByte('{')
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%q:", kv[i])
		switch v := kv[i+1].(type) {
		case string:
			fmt.Fprintf(&b, "%q", v)
		default:
			fmt.Fprintf(&b, "%v", v)
		}
	}
	b.WriteByte('}')
	return b.String()
}

// crossing finds the first sample at or above threshold, the lowest value
// before it and the peak after it.
func crossing(ts []int64, vals []float64, threshold float64) (at int64, low, peak float64, ok bool) {
	low = -1
	for i, v := range vals {
		if !ok {
			if low < 0 || v < low {
				low = v
			}
			if v >= threshold {
				at, peak, ok = ts[i], v, true
			}
			continue
		}
		peak = max(peak, v)
	}
	return at, low, peak, ok
}

func (c *Correlator) hostMetrics(ctx context.Context, systemID string, f *facts) []store.IncidentEvent {
	pts, err := c.st.HostWindow(ctx, systemID, f.window[0], f.window[1])
	if err != nil || len(pts) == 0 {
		return nil
	}
	name := f.sysNames[systemID]
	ts := make([]int64, len(pts))
	mem, disk, cpu := make([]float64, len(pts)), make([]float64, len(pts)), make([]float64, len(pts))
	for i, p := range pts {
		ts[i], mem[i], disk[i], cpu[i] = p.TS, p.MemPct, p.DiskPct, p.CPU
	}
	f.hostMemPeak[systemID] = slices.Max(mem)
	f.diskPeak[systemID] = slices.Max(disk)
	var out []store.IncidentEvent
	r := ref("systemId", systemID, "metric", "memory")
	if at, low, peak, ok := crossing(ts, mem, 90); ok {
		text := fmt.Sprintf("Memory on %s climbed from %.0f%% to %.0f%%", name, low, peak)
		if peak-low < 5 {
			text = fmt.Sprintf("Memory on %s at %.0f%%", name, peak)
		}
		out = append(out, store.IncidentEvent{TS: at, Source: "metrics", Kind: "c.host.memory", Ref: r, Text: text})
	}
	if at, _, peak, ok := crossing(ts, disk, 90); ok {
		out = append(out, store.IncidentEvent{TS: at, Source: "metrics", Kind: "c.host.disk", Ref: ref("systemId", systemID, "metric", "disk"),
			Text: fmt.Sprintf("Disk on %s is %.0f%% full", name, peak)})
	}
	if at, low, peak, ok := crossing(ts, cpu, 95); ok {
		out = append(out, store.IncidentEvent{TS: at, Source: "metrics", Kind: "c.host.cpu", Ref: ref("systemId", systemID, "metric", "cpu"),
			Text: fmt.Sprintf("CPU on %s climbed from %.0f%% to %.0f%%", name, low, peak)})
	}
	return out
}

func (c *Correlator) containerMetrics(ctx context.Context, ct containerRef, f *facts) []store.IncidentEvent {
	if ct.ID == 0 {
		return nil
	}
	pts, err := c.st.ContainerWindow(ctx, ct.ID, f.window[0], f.window[1])
	if err != nil || len(pts) == 0 {
		return nil
	}
	var ts []int64
	var pct []float64
	limit := 0.0
	for _, p := range pts {
		if p.MemLimit <= 0 {
			continue
		}
		ts, pct = append(ts, p.TS), append(pct, p.Mem/p.MemLimit*100)
		limit = p.MemLimit
	}
	if len(pct) == 0 {
		return nil
	}
	f.memPeak[ct.Name], f.memLimit[ct.Name] = slices.Max(pct), limit
	at, low, peak, ok := crossing(ts, pct, 85)
	if !ok {
		// Samples come every few seconds; a container the kernel killed
		// often dies between two of them, below 85%. A clear rise still
		// counts then.
		_, killed := f.oom[ct.Name]
		low, peak = slices.Min(pct), slices.Max(pct)
		if !killed || peak-low < 15 {
			return nil
		}
		mid := low + (peak-low)/2
		for i, v := range pct {
			if v >= mid && slices.Min(pct[:i+1]) == low {
				at = ts[i]
				break
			}
		}
		if at == 0 {
			at = ts[slices.Index(pct, peak)]
		}
	}
	text := fmt.Sprintf("Memory of %s climbed from %.0f%% to %.0f%% of its %s limit", ct.Name, low, peak, bytes(limit))
	if peak-low < 5 {
		text = fmt.Sprintf("Memory of %s at %.0f%% of its %s limit", ct.Name, peak, bytes(limit))
	}
	return []store.IncidentEvent{{TS: at, Source: "metrics", Kind: "c.container.memory", Ref: ref("containerId", ct.ID, "metric", "memory"), Text: text}}
}

func (c *Correlator) dockerEvents(ctx context.Context, systems []string, containers []containerRef, f *facts) []store.IncidentEvent {
	var out []store.IncidentEvent
	lastDie := map[string]int64{}
	lastStart := map[string]int64{}
	for _, sys := range systems {
		list, err := c.st.Events(ctx, store.EventFilter{SystemID: sys, Since: f.window[0], Until: f.window[1]}, 300)
		if err != nil {
			continue
		}
		slices.Reverse(list) // oldest first
		for _, e := range list {
			switch e.Source {
			case "agent":
				if e.Kind == "agent.disconnected" {
					f.hostOffline[sys] = true
				} else {
					delete(f.hostOffline, sys)
				}
				out = append(out, store.IncidentEvent{TS: e.TS, Source: "metrics", Kind: "c." + e.Kind, Text: e.Text, Ref: ref("systemId", sys)})
				continue
			case "container":
			default:
				continue
			}
			name := ""
			for _, ct := range containers {
				if ct.SystemID == sys && ((e.ContainerID != 0 && e.ContainerID == ct.ID) || strings.Contains(e.Text, " "+ct.Name+" ")) {
					name = ct.Name
				}
			}
			if name == "" || e.Kind == "container.create" || e.Kind == "container.destroy" {
				continue
			}
			switch e.Kind {
			case "container.oom":
				f.oom[name] = e.TS
			case "container.die":
				lastDie[name] = e.TS
				if i := strings.Index(e.Text, "(code "); i >= 0 {
					if n, err := strconv.Atoi(strings.TrimSuffix(e.Text[i+6:], ")")); err == nil {
						f.exitCodes[name] = n
					}
				}
			case "container.start", "container.restart":
				lastStart[name] = e.TS
			case "container.image_updated":
				f.updated[name] = e.Text
			}
			out = append(out, store.IncidentEvent{TS: e.TS, Source: "container", Kind: "c." + e.Kind, Text: e.Text,
				Ref: ref("containerId", e.ContainerID)})
		}
	}
	for name, d := range lastDie {
		f.restartedLate[name] = lastStart[name] > d
	}
	for _, ct := range containers {
		if ct.ID == 0 {
			continue
		}
		if row, err := c.st.Container(ctx, ct.ID); err == nil {
			f.stopped[ct.Name] = row.State == "exited" || row.State == "dead"
			// The die event can be older than the window (crashed long
			// ago); the status line still has the code.
			if _, ok := f.exitCodes[ct.Name]; !ok && f.stopped[ct.Name] {
				if code, ok := exitCode(row.Status); ok && code != 0 {
					f.exitCodes[ct.Name] = code
				}
			}
		}
	}
	return out
}

// exitCode reads "Exited (137) 5 seconds ago".
func exitCode(status string) (int, bool) {
	i := strings.Index(status, "(")
	j := strings.Index(status, ")")
	if !strings.HasPrefix(status, "Exited") || i < 0 || j < i {
		return 0, false
	}
	n, err := strconv.Atoi(status[i+1 : j])
	return n, err == nil
}

// logs keeps warnings and errors, grouping lines a stack trace apart, plus
// the last line before the container died.
func (c *Correlator) logs(ctx context.Context, ct containerRef, f *facts) []store.IncidentEvent {
	if c.Logs == nil || ct.ID == 0 {
		return nil
	}
	lines, err := c.Logs(ctx, ct.SystemID, ct.ID, f.window[0], f.window[1])
	if err != nil || len(lines) == 0 {
		return nil
	}
	type group struct {
		first, last int
		rank        int
	}
	var groups []group
	for i, l := range lines {
		lvl := l.Level
		if lvl == "" {
			lvl = logparse.Detect(l.Stream, l.Msg)
		}
		if logparse.Severity(lvl) < logparse.Severity(logparse.Warn) {
			continue
		}
		rk := logparse.Severity(lvl)
		if n := len(groups); n > 0 && l.TS-lines[groups[n-1].last].TS <= 2000 && i-groups[n-1].last <= 3 {
			groups[n-1].last = i
			groups[n-1].rank = max(groups[n-1].rank, rk)
			continue
		}
		groups = append(groups, group{i, i, rk})
	}
	if len(groups) == 0 {
		// Nothing labelled: the last words before an exit still help.
		groups = append(groups, group{len(lines) - 1, len(lines) - 1, 0})
	}
	// Keep the latest errors first, then the latest warnings: at most 4
	// error groups and 6 in all, back in time order.
	var errs, warns []group
	for _, g := range groups {
		if g.rank >= logparse.Severity(logparse.Error) {
			errs = append(errs, g)
		} else {
			warns = append(warns, g)
		}
	}
	if len(errs) > 4 {
		errs = errs[len(errs)-4:]
	}
	if room := 6 - len(errs); len(warns) > room {
		warns = warns[len(warns)-room:]
	}
	groups = append(errs, warns...)
	slices.SortFunc(groups, func(a, b group) int { return a.first - b.first })
	out := make([]store.IncidentEvent, 0, len(groups))
	for _, g := range groups {
		start := max(0, g.first-2)
		end := min(len(lines)-1, g.last+2)
		end = min(end, start+11)
		var detail []string
		for _, l := range lines[start : end+1] {
			detail = append(detail, time.UnixMilli(l.TS).UTC().Format("15:04:05.000")+"  "+l.Msg)
		}
		head := lines[g.first].Msg
		if g.rank >= logparse.Severity(logparse.Error) {
			for _, l := range lines[g.first : g.last+1] {
				lvl := l.Level
				if lvl == "" {
					lvl = logparse.Detect(l.Stream, l.Msg)
				}
				if logparse.Severity(lvl) >= logparse.Severity(logparse.Error) {
					f.logErrors[ct.Name] = l.Msg
					break
				}
			}
		}
		n := g.last - g.first + 1
		text := fmt.Sprintf("%s: %s", ct.Name, oneLine(head, 160))
		if n > 1 {
			text += fmt.Sprintf(" (+%d lines)", n-1)
		}
		out = append(out, store.IncidentEvent{TS: lines[g.first].TS, Source: "logs", Kind: "c.log", Text: text,
			Detail: strings.Join(detail, "\n"), Ref: ref("containerId", ct.ID, "ts", lines[g.first].TS)})
	}
	return out
}

func (c *Correlator) checks(ctx context.Context, id int64, f *facts) []store.IncidentEvent {
	list, err := c.st.ChecksWindow(ctx, id, f.window[0], f.window[1])
	if err != nil || len(list) == 0 {
		return nil
	}
	name := "monitor"
	if m, err := c.st.Monitor(ctx, id); err == nil {
		name = m.Name
	}
	var out []store.IncidentEvent
	for i := 0; i < len(list); i++ {
		if list[i].OK || list[i].Maint {
			continue
		}
		j := i
		for j+1 < len(list) && !list[j+1].OK {
			j++
		}
		n := j - i + 1
		text := fmt.Sprintf("%s check failed: %s", name, oneLine(list[i].Msg, 160))
		if n > 1 {
			text += fmt.Sprintf(" (%d failed checks in a row)", n)
		}
		out = append(out, store.IncidentEvent{TS: list[i].TS, Source: "uptime", Kind: "c.check.fail", Text: text, Ref: ref("monitorId", id)})
		f.checkErrors = append(f.checkErrors, list[i].Msg)
		if j+1 < len(list) {
			out = append(out, store.IncidentEvent{TS: list[j+1].TS, Source: "uptime", Kind: "c.check.ok", Text: name + " check passed again", Ref: ref("monitorId", id)})
		}
		i = j
	}
	if len(out) > 20 {
		out = out[len(out)-20:]
	}
	return out
}

// otherAlerts: alerts on the same things that belong to other incidents.
func (c *Correlator) otherAlerts(ctx context.Context, inc store.Incident, systems []string, monitors []int64) []store.IncidentEvent {
	list, err := c.st.AlertsSince(ctx, inc.StartedAt-c.Before.Milliseconds(), c.Now().UnixMilli())
	if err != nil {
		return nil
	}
	var out []store.IncidentEvent
	for _, a := range list {
		if a.IncidentID == inc.ID {
			continue
		}
		if !slices.Contains(systems, a.SystemID) && !slices.Contains(monitors, a.MonitorID) {
			continue
		}
		text := "Alert: " + a.Text
		if a.IncidentID != 0 {
			text += fmt.Sprintf(" (incident #%d)", a.IncidentID)
		}
		out = append(out, store.IncidentEvent{TS: a.StartedAt, Source: "alert", Kind: "c.alert", Text: text, Ref: ref("incidentId", a.IncidentID)})
	}
	return out
}

func summary(monitors, containers, hosts int) string {
	var parts []string
	add := func(n int, one string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %ss", n, one))
		}
	}
	add(monitors, "monitor")
	add(containers, "container")
	add(hosts, "host")
	if len(parts) == 0 {
		return ""
	}
	return "affects " + strings.Join(parts, ", ")
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func bytes(b float64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", b/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.0f MB", b/(1<<20))
	}
	return fmt.Sprintf("%.0f KB", b/(1<<10))
}
