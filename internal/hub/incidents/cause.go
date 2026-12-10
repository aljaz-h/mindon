package incidents

import (
	"fmt"
	"strings"
	"time"
)

// likelyCause applies simple rules, most specific first. Each names its
// evidence so people can judge it.
func likelyCause(f *facts, containers []containerRef, systems []string) Cause {
	for _, ct := range containers {
		if c, ok := memoryLimit(f, ct.Name); ok {
			return c
		}
	}
	for _, sys := range systems {
		name := f.sysNames[sys]
		if f.hostMemPeak[sys] >= 95 && len(f.oom) > 0 {
			return Cause{Title: "Host " + name + " ran out of memory",
				Detail:   "Memory on " + name + " was nearly full when containers were killed for using too much. Free memory or move workloads.",
				Evidence: []string{fmt.Sprintf("host memory peaked at %.0f%%", f.hostMemPeak[sys]), "OOM kill of " + keys(f.oom)}}
		}
		if f.diskPeak[sys] >= 98 {
			return Cause{Title: "Disk full on " + name,
				Detail:   "A disk on " + name + " is almost full. Writes fail when it fills up, which breaks databases and logs first.",
				Evidence: []string{fmt.Sprintf("disk %.0f%% full", f.diskPeak[sys])}}
		}
		if f.hostOffline[sys] {
			return Cause{Title: "Host " + name + " went offline",
				Detail:   "The agent on " + name + " lost its connection: the machine may be down or unreachable.",
				Evidence: []string{"agent disconnected"}}
		}
	}
	for _, ct := range containers {
		code, died := f.exitCodes[ct.Name]
		if !died || !f.stopped[ct.Name] || f.restartedLate[ct.Name] {
			continue
		}
		ev := []string{fmt.Sprintf("exit code %d", code), "not restarted"}
		detail := ct.Name + " stopped with an error and nothing restarted it."
		if u := f.updated[ct.Name]; u != "" {
			ev = append(ev, "shortly before: "+strings.TrimPrefix(u, "Container "))
			detail += " It was updated just before, so the new image is the first suspect."
		}
		if l := f.logErrors[ct.Name]; l != "" {
			ev = append(ev, "last error: "+oneLine(l, 120))
			detail += " Its last error is in the logs below."
		}
		return Cause{Title: "Container " + ct.Name + " crashed", Detail: detail + " Consider a restart policy.", Evidence: ev}
	}
	for _, msg := range f.checkErrors {
		l := strings.ToLower(msg)
		switch {
		case strings.Contains(l, "x509") || strings.Contains(l, "tls") || strings.Contains(l, "certificate"):
			return Cause{Title: "TLS certificate problem", Detail: "Checks fail during the TLS handshake: the certificate expired, doesn't match the name, or isn't trusted.",
				Evidence: []string{"check error: " + oneLine(msg, 140)}}
		case strings.Contains(l, "no such host") || strings.Contains(l, "server misbehaving") || strings.Contains(l, "dns") || strings.Contains(l, "lookup "):
			return Cause{Title: "DNS lookup failed", Detail: "The name doesn't resolve: check the DNS record and the resolver the hub uses.",
				Evidence: []string{"check error: " + oneLine(msg, 140)}}
		}
	}
	for _, ct := range containers {
		if u := f.updated[ct.Name]; u != "" {
			return Cause{Title: "Container " + ct.Name + " was just updated",
				Detail:   "The trouble started right after " + ct.Name + " began running a new image. Check its release notes, or go back by pinning the previous version tag.",
				Evidence: []string{strings.TrimPrefix(u, "Container ")}}
		}
	}
	return Cause{}
}

// memoryLimit: OOMKilled or exit 137 with memory near the limit.
func memoryLimit(f *facts, name string) (Cause, bool) {
	at, oom := f.oom[name]
	code := f.exitCodes[name]
	peak, limit := f.memPeak[name], f.memLimit[name]
	near := limit > 0 && peak >= 90
	if !oom && !(code == 137 && near) {
		return Cause{}, false
	}
	var ev []string
	if oom {
		ev = append(ev, "OOMKilled at "+time.UnixMilli(at).UTC().Format("15:04:05")+" UTC")
	}
	if code != 0 {
		ev = append(ev, fmt.Sprintf("exit code %d", code))
	}
	detail := name + " was killed by the kernel for using more memory than allowed."
	if limit > 0 {
		ev = append(ev, fmt.Sprintf("memory peaked at %.0f%% of %s limit", peak, bytes(limit)))
		detail = fmt.Sprintf("%s used %.0f%% of its %s limit and was killed by the kernel's OOM killer.", name, peak, bytes(limit))
	}
	if l := f.logErrors[name]; l != "" {
		ev = append(ev, "log: "+oneLine(l, 100))
	}
	return Cause{Title: "Container " + name + " hit its memory limit", Detail: detail + " Raise the limit or find what is using the memory.", Evidence: ev}, true
}

func keys(m map[string]int64) string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return strings.Join(out, ", ")
}
