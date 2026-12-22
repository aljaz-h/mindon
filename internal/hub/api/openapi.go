package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/aljaz-h/mindon/internal/hub/backup"
	"github.com/aljaz-h/mindon/internal/hub/images"
	"github.com/aljaz-h/mindon/internal/hub/incidents"
	"github.com/aljaz-h/mindon/internal/hub/store"
	"github.com/aljaz-h/mindon/internal/hub/update"
	"github.com/aljaz-h/mindon/internal/protocol"
	"github.com/aljaz-h/mindon/internal/version"
)

// apiRoute documents one endpoint. Request and response schemas come from
// the Go types the handlers use, so the spec cannot drift from the code;
// TestOpenAPICoversRoutes checks that every route is listed.
type apiRoute struct {
	method, path, tag, summary string
	auth                       string // "", "viewer", "editor", "admin", "session" (browser session only)
	in, out                    any    // zero values; nil = none or free-form
	query                      []string
}

type obj = map[string]any

var routeTable = []apiRoute{
	// Sign-in
	{method: "GET", path: "/api/health", tag: "Hub", summary: "Liveness check", out: obj{}},
	{method: "GET", path: "/api/setup", tag: "Sign-in", summary: "Whether first-run setup is needed, and single sign-on options", out: obj{}},
	{method: "POST", path: "/api/setup", tag: "Sign-in", summary: "Create the first admin account", in: credentials{}, out: meResponse{}},
	{method: "POST", path: "/api/auth/login", tag: "Sign-in", summary: "Sign in with email and password; may answer totpRequired with a ticket", in: credentials{}, out: meResponse{}},
	{method: "POST", path: "/api/auth/login/totp", tag: "Sign-in", summary: "Finish a sign-in with an authenticator or recovery code", in: obj{"ticket": "", "code": ""}, out: meResponse{}},
	{method: "GET", path: "/api/auth/sso/start", tag: "Sign-in", summary: "Redirect to the single sign-on provider"},
	{method: "GET", path: "/api/auth/sso/callback", tag: "Sign-in", summary: "Single sign-on redirect target"},
	{method: "GET", path: "/api/auth/me", tag: "Sign-in", summary: "The signed-in user and CSRF token", auth: "viewer", out: meResponse{}},
	{method: "POST", path: "/api/auth/logout", tag: "Sign-in", summary: "Sign out", auth: "viewer"},

	// Account
	{method: "PUT", path: "/api/account", tag: "Account", summary: "Change your display name", auth: "session", in: obj{"name": ""}},
	{method: "PUT", path: "/api/account/password", tag: "Account", summary: "Change your password (signs out other sessions)", auth: "session", in: obj{"current": "", "new": ""}},
	{method: "GET", path: "/api/account/2fa", tag: "Account", summary: "Two-factor status and recovery codes left", auth: "session", out: obj{"enabled": false, "recoveryLeft": 0}},
	{method: "POST", path: "/api/account/2fa/setup", tag: "Account", summary: "Start two-factor setup: secret, otpauth URI and QR code", auth: "session", out: obj{"secret": "", "uri": "", "qr": ""}},
	{method: "POST", path: "/api/account/2fa/enable", tag: "Account", summary: "Confirm with a code; returns recovery codes once", auth: "session", in: obj{"code": ""}, out: obj{"recoveryCodes": []string{}}},
	{method: "POST", path: "/api/account/2fa/disable", tag: "Account", summary: "Turn two-factor sign-in off", auth: "session", in: obj{"password": "", "code": ""}},
	{method: "POST", path: "/api/account/2fa/recovery", tag: "Account", summary: "Replace recovery codes", auth: "session", in: obj{"password": "", "code": ""}, out: obj{"recoveryCodes": []string{}}},
	{method: "GET", path: "/api/api-keys", tag: "Account", summary: "Your API keys (admins: ?all=1 for everyone's)", auth: "session", out: []store.APIKey{}, query: []string{"all"}},
	{method: "POST", path: "/api/api-keys", tag: "Account", summary: "Create an API key; the token is shown once", auth: "session", in: obj{"name": "", "role": "", "expiresInDays": 0}, out: obj{"key": store.APIKey{}, "token": ""}},
	{method: "DELETE", path: "/api/api-keys/{id}", tag: "Account", summary: "Revoke an API key", auth: "session"},

	// Users
	{method: "GET", path: "/api/users", tag: "Users", summary: "All accounts", auth: "admin", out: []store.User{}},
	{method: "POST", path: "/api/users", tag: "Users", summary: "Add an account", auth: "admin", in: obj{"email": "", "name": "", "role": "", "password": ""}, out: store.User{}},
	{method: "PUT", path: "/api/users/{id}", tag: "Users", summary: "Change name and role", auth: "admin", in: obj{"name": "", "role": ""}},
	{method: "DELETE", path: "/api/users/{id}", tag: "Users", summary: "Remove an account", auth: "admin"},
	{method: "POST", path: "/api/users/{id}/reset", tag: "Users", summary: "Set a new password and/or turn off two-factor for a locked-out user", auth: "admin", in: obj{"password": "", "disableTwoFactor": false}},

	// Servers and containers
	{method: "GET", path: "/api/overview", tag: "Servers", summary: "Everything the overview shows", auth: "viewer", out: overviewResponse{}},
	{method: "GET", path: "/api/systems", tag: "Servers", summary: "Servers with live metrics", auth: "viewer", out: []SystemView{}},
	{method: "GET", path: "/api/systems/{id}", tag: "Servers", summary: "One server with disks and containers", auth: "viewer", out: systemDetail{}},
	{method: "PATCH", path: "/api/systems/{id}", tag: "Servers", summary: "Rename or tag a server", auth: "editor", in: systemInput{}, out: store.System{}},
	{method: "DELETE", path: "/api/systems/{id}", tag: "Servers", summary: "Remove a server and revoke its agent key", auth: "admin"},
	{method: "GET", path: "/api/systems/{id}/metrics", tag: "Servers", summary: "Host metric history", auth: "viewer", out: store.HostSeries{}, query: []string{"range"}},
	{method: "GET", path: "/api/systems/{id}/container-metrics", tag: "Servers", summary: "CPU and memory history of every container on a server", auth: "viewer", out: store.SystemContainerSeries{}, query: []string{"range"}},
	{method: "GET", path: "/api/containers/{id}/instances", tag: "Containers", summary: "Docker containers that had this name: the current one and those it replaced", auth: "viewer", out: []store.ContainerInstance{}},
	{method: "GET", path: "/api/containers/{id}/inspect", tag: "Containers", summary: "docker inspect, with secret-looking environment values masked", auth: "admin"},
	{method: "GET", path: "/api/security", tag: "Hub", summary: "Security overview: sign-in, two-factor use, proxies, container actions", auth: "admin", out: securityOverview{}},
	{method: "GET", path: "/api/systems/{id}/detail", tag: "Servers", summary: "Detail series: CPU states and cores, disks, filesystems, interfaces or GPUs", auth: "viewer", out: store.DetailSeries{}, query: []string{"group", "range"}},
	{method: "PUT", path: "/api/systems/{id}/settings", tag: "Servers", summary: "Container actions and log storage switches", auth: "admin", in: store.SystemSettings{}, out: store.System{}},
	{method: "POST", path: "/api/systems/{id}/update", tag: "Servers", summary: "Ask the agent to install the latest release", auth: "admin", out: protocol.ActionResult{}},
	{method: "POST", path: "/api/enrollments", tag: "Servers", summary: "Add a server: one-time token and install command", auth: "admin", in: obj{"name": ""}, out: enrollmentResponse{}},
	{method: "POST", path: "/api/demo/connect/{id}", tag: "Servers", summary: "Demo mode: pretend an agent connected", auth: "admin"},
	{method: "GET", path: "/api/containers", tag: "Containers", summary: "All containers with live metrics", auth: "viewer", out: []containerRow{}},
	{method: "GET", path: "/api/containers/{id}", tag: "Containers", summary: "One container", auth: "viewer", out: containerDetail{}},
	{method: "PATCH", path: "/api/containers/{id}", tag: "Containers", summary: "Container log storage", auth: "editor", in: obj{"logStorage": ""}},
	{method: "GET", path: "/api/containers/{id}/metrics", tag: "Containers", summary: "Container metric history", auth: "viewer", out: store.ContainerSeries{}, query: []string{"range"}},
	{method: "POST", path: "/api/containers/{id}/actions", tag: "Containers", summary: "start, stop, restart, recreate or remove", auth: "admin", in: obj{"action": ""}, out: protocol.ActionResult{}},
	{method: "GET", path: "/api/containers/{id}/shell", tag: "Containers", summary: "WebSocket: interactive shell", auth: "admin"},

	// Start page
	{method: "GET", path: "/api/start", tag: "Start page", summary: "Groups, tiles and settings", auth: "viewer", out: startPage{}},
	{method: "PUT", path: "/api/start/settings", tag: "Start page", summary: "Title, public view and its domain", auth: "admin", in: startSettings{}, out: startSettings{}},
	{method: "POST", path: "/api/start/groups", tag: "Start page", summary: "Add a group", auth: "editor", in: store.StartGroup{}, out: store.StartGroup{}},
	{method: "PUT", path: "/api/start/groups/{id}", tag: "Start page", summary: "Rename a group", auth: "editor", in: store.StartGroup{}, out: store.StartGroup{}},
	{method: "DELETE", path: "/api/start/groups/{id}", tag: "Start page", summary: "Delete a group; its tiles stay, ungrouped", auth: "editor"},
	{method: "POST", path: "/api/start/tiles", tag: "Start page", summary: "Add a tile", auth: "editor", in: store.StartTile{}, out: store.StartTile{}},
	{method: "PUT", path: "/api/start/tiles/{id}", tag: "Start page", summary: "Change a tile", auth: "editor", in: store.StartTile{}, out: store.StartTile{}},
	{method: "DELETE", path: "/api/start/tiles/{id}", tag: "Start page", summary: "Delete a tile", auth: "editor"},
	{method: "PUT", path: "/api/start/layout", tag: "Start page", summary: "Save the order of groups and tiles", auth: "editor", in: startLayout{}},
	{method: "GET", path: "/api/start/suggestions", tag: "Start page", summary: "Tiles for running containers that serve a web app", auth: "editor", out: []tileSuggestion{}},
	{method: "POST", path: "/api/start/icons", tag: "Start page", summary: "Upload an icon (base64, up to 256 KB)", auth: "editor", in: obj{"data": ""}, out: iconResponse{}},
	{method: "POST", path: "/api/start/icons/fetch", tag: "Start page", summary: "Fetch an app's own icon from its address", auth: "editor", in: obj{"url": ""}, out: iconResponse{}},
	{method: "GET", path: "/api/public/start", tag: "Start page", summary: "The public start page, when turned on", out: publicStart{}},
	{method: "GET", path: "/api/public/start-icons/{id}", tag: "Start page", summary: "A stored icon"},

	// Image updates
	{method: "GET", path: "/api/image-updates", tag: "Image updates", summary: "Every container's image update status", auth: "viewer", out: imageUpdatesResponse{}},
	{method: "POST", path: "/api/image-updates/check", tag: "Image updates", summary: "Ask the registries now", auth: "editor", out: obj{"started": false}},
	{method: "GET", path: "/api/image-updates/settings", tag: "Image updates", summary: "Schedule and notifications", auth: "admin", out: images.Settings{}},
	{method: "PUT", path: "/api/image-updates/settings", tag: "Image updates", summary: "Change schedule and notifications", auth: "admin", in: images.Settings{}, out: images.Settings{}},
	{method: "GET", path: "/api/registries", tag: "Image updates", summary: "Registries with saved credentials (passwords are never returned)", auth: "admin", out: []store.Registry{}},
	{method: "POST", path: "/api/registries", tag: "Image updates", summary: "Save credentials for a private registry", auth: "admin", in: registryInput{}, out: store.Registry{}},
	{method: "PUT", path: "/api/registries/{id}", tag: "Image updates", summary: "Change saved credentials; an empty password keeps the old one", auth: "admin", in: registryInput{}, out: store.Registry{}},
	{method: "DELETE", path: "/api/registries/{id}", tag: "Image updates", summary: "Forget a registry's credentials", auth: "admin"},

	// Logs
	{method: "GET", path: "/api/logs/search", tag: "Logs", summary: "Search stored logs", auth: "viewer", out: obj{}, query: []string{"q", "regex", "containers", "from", "to", "level", "limit", "before"}},
	{method: "GET", path: "/api/logs/around", tag: "Logs", summary: "Stored lines around a moment", auth: "viewer", out: obj{}, query: []string{"container", "ts"}},
	{method: "GET", path: "/api/logs/export", tag: "Logs", summary: "Download stored logs as .log", auth: "viewer", query: []string{"container", "from", "to"}},
	{method: "GET", path: "/api/logs/settings", tag: "Logs", summary: "Log storage settings and usage", auth: "viewer", out: logSettingsResponse{}},
	{method: "PUT", path: "/api/logs/settings", tag: "Logs", summary: "Change log retention and size cap", auth: "admin", out: logSettingsResponse{}},
	{method: "GET", path: "/api/log-alerts", tag: "Logs", summary: "Log pattern alerts", auth: "viewer", out: []store.LogAlert{}},
	{method: "POST", path: "/api/log-alerts", tag: "Logs", summary: "Add a log pattern alert", auth: "editor", in: logAlertInput{}, out: store.LogAlert{}},
	{method: "PUT", path: "/api/log-alerts/{id}", tag: "Logs", summary: "Change a log pattern alert", auth: "editor", in: logAlertInput{}, out: store.LogAlert{}},
	{method: "DELETE", path: "/api/log-alerts/{id}", tag: "Logs", summary: "Delete a log pattern alert", auth: "editor"},
	{method: "GET", path: "/api/audit", tag: "Logs", summary: "Audit log", auth: "admin", out: []store.AuditEntry{}},

	// Monitors
	{method: "GET", path: "/api/monitors", tag: "Monitors", summary: "Monitors with uptime and recent checks", auth: "viewer", out: []monitorView{}},
	{method: "POST", path: "/api/monitors", tag: "Monitors", summary: "Add a monitor", auth: "editor", in: monitorInput{}, out: monitorView{}},
	{method: "POST", path: "/api/monitors/test", tag: "Monitors", summary: "Run a check without saving", auth: "editor", in: monitorInput{}, out: obj{"ok": false, "msg": "", "latencyMs": 0.0, "certExpiresAt": 0}},
	{method: "GET", path: "/api/monitors/suggestions", tag: "Monitors", summary: "Monitors suggested from ports and proxy labels", auth: "viewer", out: []suggestion{}},
	{method: "GET", path: "/api/monitors/{id}", tag: "Monitors", summary: "One monitor with recent checks and notifications", auth: "viewer", out: obj{}},
	{method: "PUT", path: "/api/monitors/{id}", tag: "Monitors", summary: "Change a monitor", auth: "editor", in: monitorInput{}, out: monitorView{}},
	{method: "DELETE", path: "/api/monitors/{id}", tag: "Monitors", summary: "Delete a monitor", auth: "editor"},
	{method: "POST", path: "/api/monitors/{id}/pause", tag: "Monitors", summary: "Pause or resume", auth: "editor", in: obj{"paused": false}},
	{method: "POST", path: "/api/monitors/{id}/test", tag: "Monitors", summary: "Run a saved monitor's check now", auth: "editor", out: obj{}},
	{method: "GET", path: "/api/monitors/{id}/series", tag: "Monitors", summary: "Latency history", auth: "viewer", out: []store.LatencyPoint{}, query: []string{"range"}},
	{method: "GET", path: "/api/notifications", tag: "Monitors", summary: "Sent notifications", auth: "viewer", out: []store.Notification{}, query: []string{"monitor"}},
	{method: "GET", path: "/api/maintenance", tag: "Monitors", summary: "Maintenance windows", auth: "viewer", out: []store.Maintenance{}},
	{method: "POST", path: "/api/maintenance", tag: "Monitors", summary: "Add a maintenance window", auth: "editor", in: store.Maintenance{}, out: store.Maintenance{}},
	{method: "PUT", path: "/api/maintenance/{id}", tag: "Monitors", summary: "Change a maintenance window", auth: "editor", in: store.Maintenance{}, out: store.Maintenance{}},
	{method: "DELETE", path: "/api/maintenance/{id}", tag: "Monitors", summary: "Delete a maintenance window", auth: "editor"},
	{method: "GET", path: "/push/{token}", tag: "Monitors", summary: "Heartbeat for push monitors (status, msg, ping query)", out: obj{"ok": true}, query: []string{"status", "msg", "ping"}},
	{method: "POST", path: "/push/{token}", tag: "Monitors", summary: "Heartbeat for push monitors", out: obj{"ok": true}},

	// Notifications
	{method: "GET", path: "/api/push", tag: "Notifications", summary: "Your devices with push notifications, and the key browsers subscribe with (browser session only)", auth: "viewer", out: pushStatus{}},
	{method: "POST", path: "/api/push/devices", tag: "Notifications", summary: "Turn on push for this browser (browser session only)", auth: "viewer", in: pushDeviceInput{}, out: store.PushDevice{}},
	{method: "DELETE", path: "/api/push/devices/{id}", tag: "Notifications", summary: "Turn off push for one of your devices (browser session only)", auth: "viewer"},
	{method: "GET", path: "/api/channels", tag: "Notifications", summary: "Notification channels (secrets redacted)", auth: "viewer", out: []channelView{}},
	{method: "POST", path: "/api/channels", tag: "Notifications", summary: "Add a channel", auth: "admin", in: channelInput{}, out: channelView{}},
	{method: "POST", path: "/api/channels/test", tag: "Notifications", summary: "Send a test message with unsaved settings", auth: "admin", in: channelInput{}},
	{method: "PUT", path: "/api/channels/{id}", tag: "Notifications", summary: "Change a channel", auth: "admin", in: channelInput{}, out: channelView{}},
	{method: "DELETE", path: "/api/channels/{id}", tag: "Notifications", summary: "Delete a channel", auth: "admin"},
	{method: "POST", path: "/api/channels/{id}/test", tag: "Notifications", summary: "Send a test message", auth: "admin"},

	// Incidents
	{method: "GET", path: "/api/incidents", tag: "Incidents", summary: "Incidents, newest first", auth: "viewer", out: []incidentRow{}, query: []string{"status"}},
	{method: "GET", path: "/api/incidents/{id}", tag: "Incidents", summary: "Timeline, likely cause and linked items", auth: "viewer", out: incidentDetail{}},
	{method: "POST", path: "/api/incidents/{id}/{action}", tag: "Incidents", summary: "ack, silence, note or correlate", auth: "editor", in: obj{"minutes": 0, "text": ""}, out: store.Incident{}},
	{method: "POST", path: "/api/incidents/{id}/post", tag: "Incidents", summary: "Post to the linked status pages", auth: "editor", out: obj{"pages": []string{}}},
	{method: "GET", path: "/api/alert-rules", tag: "Incidents", summary: "Threshold rules, metrics and what is firing", auth: "viewer", out: obj{"rules": []store.AlertRule{}}},
	{method: "POST", path: "/api/alert-rules", tag: "Incidents", summary: "Add a rule", auth: "editor", in: store.AlertRule{}, out: store.AlertRule{}},
	{method: "PUT", path: "/api/alert-rules/{id}", tag: "Incidents", summary: "Change a rule", auth: "editor", in: store.AlertRule{}, out: store.AlertRule{}},
	{method: "DELETE", path: "/api/alert-rules/{id}", tag: "Incidents", summary: "Delete a rule", auth: "editor"},
	{method: "GET", path: "/api/silences", tag: "Incidents", summary: "Active silences and quiet hours", auth: "viewer", out: obj{"silences": []store.Silence{}, "quietHours": incidents.QuietHours{}}},
	{method: "POST", path: "/api/silences", tag: "Incidents", summary: "Silence a server, container or monitor", auth: "editor", out: store.Silence{}},
	{method: "DELETE", path: "/api/silences/{id}", tag: "Incidents", summary: "End a silence", auth: "editor"},
	{method: "PUT", path: "/api/settings/quiet-hours", tag: "Incidents", summary: "Quiet hours", auth: "admin", in: incidents.QuietHours{}, out: incidents.QuietHours{}},

	// Status pages
	{method: "GET", path: "/api/status-pages", tag: "Status pages", summary: "Status pages", auth: "viewer", out: []store.StatusPage{}},
	{method: "POST", path: "/api/status-pages", tag: "Status pages", summary: "Add a status page", auth: "editor", in: store.StatusPage{}, out: store.StatusPage{}},
	{method: "GET", path: "/api/status-pages/{id}", tag: "Status pages", summary: "One status page with its incident posts", auth: "viewer", out: obj{"page": store.StatusPage{}, "incidents": []store.StatusIncident{}}},
	{method: "PUT", path: "/api/status-pages/{id}", tag: "Status pages", summary: "Change a status page", auth: "editor", in: store.StatusPage{}, out: store.StatusPage{}},
	{method: "DELETE", path: "/api/status-pages/{id}", tag: "Status pages", summary: "Delete a status page", auth: "editor"},
	{method: "POST", path: "/api/status-pages/{id}/incidents", tag: "Status pages", summary: "Post an incident update", auth: "editor", in: store.StatusIncident{}, out: store.StatusIncident{}},
	{method: "PUT", path: "/api/status-pages/{id}/incidents/{iid}", tag: "Status pages", summary: "Change an incident post", auth: "editor", in: store.StatusIncident{}, out: store.StatusIncident{}},
	{method: "DELETE", path: "/api/status-pages/{id}/incidents/{iid}", tag: "Status pages", summary: "Delete an incident post", auth: "editor"},
	{method: "GET", path: "/api/public/status", tag: "Status pages", summary: "Public: the status page for this custom domain", out: publicPage{}},
	{method: "GET", path: "/api/public/status/{slug}", tag: "Status pages", summary: "Public: a published status page", out: publicPage{}},
	{method: "GET", path: "/api/public/badge/{slug}", tag: "Status pages", summary: "Public: SVG badge for a status page", query: []string{"label"}},
	{method: "GET", path: "/api/public/badge/{slug}/{monitor}", tag: "Status pages", summary: "Public: SVG badge for a monitor on a published page", query: []string{"type", "window", "label"}},

	// Hub
	{method: "GET", path: "/api/updates", tag: "Hub", summary: "Whether a newer release exists", auth: "viewer", out: update.Info{}},
	{method: "GET", path: "/api/backups", tag: "Hub", summary: "Backup settings and history", auth: "admin", out: obj{"settings": backupSettingsView{}, "runs": []store.BackupRun{}}},
	{method: "PUT", path: "/api/backups/settings", tag: "Hub", summary: "Scheduled backups: folder or S3", auth: "admin", in: backup.Settings{}, out: backupSettingsView{}},
	{method: "POST", path: "/api/backups/run", tag: "Hub", summary: "Back up now to the configured target", auth: "admin", out: store.BackupRun{}},
	{method: "GET", path: "/api/backups/download", tag: "Hub", summary: "Download a gzip-compressed copy of the database", auth: "admin"},
	{method: "POST", path: "/api/backups/restore", tag: "Hub", summary: "Upload a backup (application/gzip or application/octet-stream); applied at the next start", auth: "session"},
	{method: "POST", path: "/api/hub/restart", tag: "Hub", summary: "Restart the hub in place", auth: "session"},
	{method: "GET", path: "/api/ws", tag: "Hub", summary: "WebSocket: live updates and log streams", auth: "viewer"},
	{method: "GET", path: "/api/openapi.json", tag: "Hub", summary: "This document"},
	{method: "GET", path: "/metrics", tag: "Hub", summary: "Prometheus metrics (API key unless MINDON_METRICS_PUBLIC)", auth: "viewer"},
	{method: "GET", path: "/install.sh", tag: "Hub", summary: "Agent installer script"},
	{method: "GET", path: "/agent/connect", tag: "Hub", summary: "WebSocket for agents (agent key or enrollment token)"},
}

// schemaGen turns Go types into JSON Schema, collecting named structs as
// components.
type schemaGen struct {
	comps map[string]any
	names map[reflect.Type]string
}

func (g *schemaGen) name(t reflect.Type) string {
	if n, ok := g.names[t]; ok {
		return n
	}
	n := t.Name()
	for _, other := range g.names {
		if other == n { // same name, other package
			pkg := t.PkgPath()[strings.LastIndex(t.PkgPath(), "/")+1:]
			n = strings.ToUpper(pkg[:1]) + pkg[1:] + n
			break
		}
	}
	if n != "" {
		n = strings.ToUpper(n[:1]) + n[1:]
	}
	g.names[t] = n
	return n
}

var rawJSON = reflect.TypeOf(json.RawMessage(nil))

func (g *schemaGen) schema(v any) any {
	if v == nil {
		return obj{"type": "object"}
	}
	if m, ok := v.(obj); ok {
		props := obj{}
		for k, x := range m {
			props[k] = g.schema(x)
		}
		return obj{"type": "object", "properties": props}
	}
	return g.typ(reflect.TypeOf(v))
}

func (g *schemaGen) typ(t reflect.Type) any {
	if t == rawJSON {
		return obj{}
	}
	switch t.Kind() {
	case reflect.Pointer:
		s := g.typ(t.Elem())
		return obj{"anyOf": []any{s, obj{"type": "null"}}}
	case reflect.Bool:
		return obj{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return obj{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return obj{"type": "number"}
	case reflect.String:
		return obj{"type": "string"}
	case reflect.Slice, reflect.Array:
		return obj{"type": "array", "items": g.typ(t.Elem())}
	case reflect.Map:
		return obj{"type": "object", "additionalProperties": g.typ(t.Elem())}
	case reflect.Interface:
		return obj{}
	case reflect.Struct:
		if t.Name() == "" {
			return g.structSchema(t)
		}
		n := g.name(t)
		if _, ok := g.comps[n]; !ok {
			g.comps[n] = obj{} // placeholder for recursive types
			g.comps[n] = g.structSchema(t)
		}
		return obj{"$ref": "#/components/schemas/" + n}
	}
	return obj{}
}

func (g *schemaGen) structSchema(t reflect.Type) any {
	props := obj{}
	var required []string
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for i := range t.NumField() {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" || (!f.IsExported() && !f.Anonymous) {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					walk(ft)
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			props[name] = g.typ(f.Type)
			if !strings.Contains(opts, "omitempty") && f.Type.Kind() != reflect.Pointer {
				required = append(required, name)
			}
		}
	}
	walk(t)
	s := obj{"type": "object", "properties": props}
	if len(required) > 0 {
		sort.Strings(required)
		s["required"] = required
	}
	return s
}

var (
	openapiOnce sync.Once
	openapiDoc  []byte
)

// OpenAPI builds the OpenAPI 3.1 document.
func OpenAPI() []byte {
	openapiOnce.Do(func() {
		g := &schemaGen{comps: map[string]any{}, names: map[reflect.Type]string{}}
		paths := obj{}
		for _, rt := range routeTable {
			op := obj{"summary": rt.summary, "tags": []string{rt.tag}, "operationId": strings.ToLower(rt.method) + opID(rt.path)}
			var params []any
			for _, seg := range strings.Split(rt.path, "/") {
				if strings.HasPrefix(seg, "{") {
					params = append(params, obj{"name": strings.Trim(seg, "{}"), "in": "path", "required": true, "schema": obj{"type": "string"}})
				}
			}
			for _, q := range rt.query {
				params = append(params, obj{"name": q, "in": "query", "schema": obj{"type": "string"}})
			}
			if params != nil {
				op["parameters"] = params
			}
			if rt.in != nil {
				op["requestBody"] = obj{"required": true, "content": obj{"application/json": obj{"schema": g.schema(rt.in)}}}
			}
			resp := obj{"description": "OK"}
			if rt.out != nil {
				resp["content"] = obj{"application/json": obj{"schema": g.schema(rt.out)}}
			}
			responses := obj{"200": resp, "default": obj{"description": "Error", "content": obj{"application/json": obj{"schema": obj{"$ref": "#/components/schemas/Error"}}}}}
			op["responses"] = responses
			switch rt.auth {
			case "":
				op["security"] = []any{}
			case "session":
				op["security"] = []any{obj{"session": []string{}}}
				op["description"] = "Needs a browser session; API keys are refused."
			default:
				op["description"] = "Role: " + rt.auth + " or higher."
			}
			p, _ := paths[rt.path].(obj)
			if p == nil {
				p = obj{}
				paths[rt.path] = p
			}
			p[strings.ToLower(rt.method)] = op
		}
		g.comps["Error"] = obj{"type": "object", "properties": obj{"error": obj{"type": "string"}}, "required": []string{"error"}}
		doc := obj{
			"openapi": "3.1.0",
			"info": obj{"title": "Mindon API", "version": version.Version,
				"description": "Everything the web app does goes through this API. Scripts authenticate with an API key (Settings → API keys) sent as `Authorization: Bearer mdk_…`; the key acts with the lower of its own role and its owner's. Browser sessions use a cookie plus the `X-CSRF-Token` header on writes. Write requests send `Content-Type: application/json`. Times are unix milliseconds."},
			"servers": []any{obj{"url": "/"}},
			"paths":   paths,
			"components": obj{
				"schemas": g.comps,
				"securitySchemes": obj{
					"apiKey":  obj{"type": "http", "scheme": "bearer", "description": "API key, mdk_…"},
					"session": obj{"type": "apiKey", "in": "cookie", "name": sessionCookie, "description": "Browser session; writes also need X-CSRF-Token"},
				},
			},
			"security": []any{obj{"apiKey": []string{}}, obj{"session": []string{}}},
		}
		openapiDoc, _ = json.MarshalIndent(doc, "", "  ")
	})
	return openapiDoc
}

func opID(path string) string {
	var b strings.Builder
	for _, seg := range strings.Split(path, "/") {
		seg = strings.Trim(seg, "{}")
		if seg == "" || seg == "api" {
			continue
		}
		for _, part := range strings.FieldsFunc(seg, func(r rune) bool { return r == '-' || r == '.' || r == '_' }) {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(OpenAPI())
}
