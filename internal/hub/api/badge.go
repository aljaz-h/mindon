package api

import (
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aljaz-h/mindon/internal/hub/store"
)

// Badge colours: the dark theme's status colours, deepened so white text
// on them stays readable (4.5:1).
const (
	badgeOK    = "#15803d"
	badgeWarn  = "#b45309"
	badgeBad   = "#b91c1c"
	badgeIdle  = "#52525b"
	badgeLabel = "#3f3f46"
)

// textWidth approximates rendered width of 11px Verdana, as shields.io
// badges use, without shipping font metrics.
func textWidth(s string) int {
	w := 0.0
	for _, r := range s {
		switch {
		case strings.ContainsRune("ijl.,:;!|' ", r):
			w += 3.6
		case strings.ContainsRune("mwMW%", r):
			w += 10.5
		case r >= 'A' && r <= 'Z':
			w += 7.8
		default:
			w += 6.8
		}
	}
	return int(w + 0.5)
}

// badgeSVG draws a flat two-part badge.
func badgeSVG(label, message, color string) []byte {
	lw, mw := textWidth(label)+12, textWidth(message)+12
	tw := lw + mw
	l, m := html.EscapeString(label), html.EscapeString(message)
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="%s: %s">`+
		`<title>%s: %s</title>`+
		`<clipPath id="r"><rect width="%d" height="20" rx="3" fill="#fff"/></clipPath>`+
		`<g clip-path="url(#r)"><rect width="%d" height="20" fill="%s"/><rect x="%d" width="%d" height="20" fill="%s"/></g>`+
		`<g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11">`+
		`<text x="%d" y="14">%s</text><text x="%d" y="14">%s</text></g></svg>`,
		tw, l, m, l, m, tw, lw, badgeLabel, lw, mw, color, lw/2, l, lw+mw/2, m))
}

func writeBadge(w http.ResponseWriter, label, message, color string) {
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	// Embeddable anywhere (READMEs, wikis), unlike the app itself.
	w.Header().Del("X-Frame-Options")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	_, _ = w.Write(badgeSVG(label, message, color))
}

func monitorStatusBadge(status string) (string, string) {
	switch status {
	case store.MonitorUp:
		return "up", badgeOK
	case store.MonitorDown:
		return "down", badgeBad
	case store.MonitorMaintenance:
		return "maintenance", badgeWarn
	case store.MonitorPaused:
		return "paused", badgeIdle
	}
	return "pending", badgeIdle
}

// statusBadge serves /api/public/badge/{slug}[/{monitor}]?type=status|uptime|latency.
// Only monitors on a published status page have badges, so a badge never
// reveals more than the page already does.
func (s *Server) statusBadge(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.Store.StatusPageBySlug(ctx, chi.URLParam(r, "slug"))
	if err != nil || !p.Published {
		writeBadge(w, "status", "not found", badgeIdle)
		return
	}
	monitors, err := s.Store.Monitors(ctx)
	if err != nil {
		writeBadge(w, "status", "error", badgeIdle)
		return
	}
	onPage := map[int64]bool{}
	for _, g := range p.Groups {
		for _, id := range g.Monitors {
			onPage[id] = true
		}
	}
	label := strings.TrimSpace(r.URL.Query().Get("label"))
	if len(label) > 40 {
		label = label[:40]
	}

	raw := chi.URLParam(r, "monitor")
	if raw == "" {
		// The whole page: like the page's own headline.
		down, maint, total := 0, 0, 0
		for _, m := range monitors {
			if !onPage[m.ID] {
				continue
			}
			total++
			switch m.Status {
			case store.MonitorDown:
				down++
			case store.MonitorMaintenance:
				maint++
			}
		}
		msg, color := "operational", badgeOK
		switch {
		case down > 0 && down == total:
			msg, color = "outage", badgeBad
		case down > 0:
			msg, color = "degraded", badgeWarn
		case maint > 0:
			msg, color = "maintenance", badgeWarn
		}
		writeBadge(w, firstNonEmpty(label, p.Title), msg, color)
		return
	}
	id, err := strconv.ParseInt(strings.TrimSuffix(raw, ".svg"), 10, 64)
	var mon *store.Monitor
	for i := range monitors {
		if monitors[i].ID == id && onPage[id] {
			mon = &monitors[i]
		}
	}
	if err != nil || mon == nil {
		writeBadge(w, "status", "not found", badgeIdle)
		return
	}
	switch r.URL.Query().Get("type") {
	case "uptime":
		stats, _ := s.Store.MonitorStats(ctx, time.Now())
		st := stats[mon.ID]
		days := "30d"
		v := st.Uptime30d
		if r.URL.Query().Get("window") == "24h" {
			days, v = "24h", st.Uptime24h
		}
		if v == nil {
			writeBadge(w, firstNonEmpty(label, "uptime "+days), "no data", badgeIdle)
			return
		}
		color := badgeOK
		switch {
		case *v < 95:
			color = badgeBad
		case *v < 99:
			color = badgeWarn
		}
		writeBadge(w, firstNonEmpty(label, "uptime "+days), strconv.FormatFloat(*v, 'f', 2, 64)+"%", color)
	case "latency":
		if mon.LastLatencyMS == nil {
			writeBadge(w, firstNonEmpty(label, mon.Name), "no data", badgeIdle)
			return
		}
		writeBadge(w, firstNonEmpty(label, mon.Name), fmt.Sprintf("%.0f ms", *mon.LastLatencyMS), badgeOK)
	default:
		msg, color := monitorStatusBadge(mon.Status)
		writeBadge(w, firstNonEmpty(label, mon.Name), msg, color)
	}
}
