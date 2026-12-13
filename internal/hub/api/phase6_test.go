package api

import (
	"encoding/json"
	"github.com/aljaz-h/mindon/internal/protocol"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/aljaz-h/mindon/internal/hub/config"
	"github.com/aljaz-h/mindon/internal/hub/images"
)

func TestRegistriesAndImageUpdates(t *testing.T) {
	h := newTestHubWith(t, config.Config{}, func(s *Server) {
		s.Images = images.New(s.Store, s.Box, s.Live, s.Notifier, slog.New(slog.NewTextHandler(io.Discard, nil)))
	})
	h.setup(t)

	code, out := h.do(t, "POST", "/api/registries", map[string]any{"host": "https://GHCR.io/", "username": "me", "password": "ghp_secret"})
	if code != http.StatusOK || out["host"] != "ghcr.io" || out["hasSecret"] != true {
		t.Fatalf("save: %d %v", code, out)
	}
	id := int64(out["id"].(float64))
	if code, _ := h.do(t, "POST", "/api/registries", map[string]any{"host": "ghcr.io", "username": "x", "password": "y"}); code != http.StatusConflict {
		t.Fatalf("duplicate: %d", code)
	}
	if code, out := h.do(t, "POST", "/api/registries", map[string]any{"host": "not a host", "password": "y"}); code != http.StatusBadRequest {
		t.Fatalf("bad host: %d %v", code, out)
	}
	// Keeping the password on an edit, and never returning it.
	// A plain-HTTP registry on the LAN needs no credentials; other half-filled forms are refused.
	if code, out := h.do(t, "POST", "/api/registries", map[string]any{"host": "registry.lan:5000", "insecure": true}); code != http.StatusOK {
		t.Fatalf("plain HTTP registry without credentials: %d %v", code, out)
	}
	for _, in := range []map[string]any{{"host": "quay.io"}, {"host": "quay.io", "password": "token-only"}} {
		if code, _ := h.do(t, "POST", "/api/registries", in); code != http.StatusBadRequest {
			t.Fatalf("%v: want 400, got %d", in, code)
		}
	}
	if code, out := h.do(t, "PUT", "/api/registries/"+itoa(id), map[string]any{"host": "ghcr.io", "username": "me2"}); code != http.StatusOK || out["hasSecret"] != true {
		t.Fatalf("edit: %d %v", code, out)
	}
	req, _ := http.NewRequest("GET", h.URL+"/api/registries", nil)
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "ghp_secret") || strings.Contains(string(body), `"secret"`) || !strings.Contains(string(body), "me2") {
		t.Fatalf("registries leak or miss data: %s", body)
	}

	if code, out := h.do(t, "GET", "/api/image-updates", nil); code != http.StatusOK || out["enabled"] != true {
		t.Fatalf("list: %d %v", code, out)
	}
	if code, out := h.do(t, "PUT", "/api/image-updates/settings", map[string]any{"enabled": true, "everyHours": 0}); code != http.StatusBadRequest {
		t.Fatalf("bad settings: %d %v", code, out)
	}

	h.do(t, "POST", "/api/users", map[string]any{"email": "v@example.com", "role": "viewer", "password": "viewer-pass", "mustChangePassword": false})
	v := h.as(t, "v@example.com", "viewer-pass")
	if code, _ := v.do(t, "GET", "/api/registries", nil); code != http.StatusForbidden {
		t.Fatalf("viewer reads registries: %d", code)
	}
	if code, _ := v.do(t, "POST", "/api/image-updates/check", nil); code != http.StatusForbidden {
		t.Fatalf("viewer starts a check: %d", code)
	}
	if code, _ := v.do(t, "GET", "/api/image-updates", nil); code != http.StatusOK {
		t.Fatalf("viewer list: %d", code)
	}
	if code, _ := h.do(t, "DELETE", "/api/registries/"+itoa(id), nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
}

func TestStartPage(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	ctx := t.Context()

	code, g := h.do(t, "POST", "/api/start/groups", map[string]any{"name": "Media"})
	if code != http.StatusOK {
		t.Fatalf("group: %d %v", code, g)
	}
	gid := int64(g["id"].(float64))
	for _, bad := range []map[string]any{
		{"name": "x", "url": "javascript:alert(1)"},
		{"name": "x", "url": "data:text/html,hi"},
		{"name": "", "url": "http://a"},
		{"name": "x", "url": "http://a", "icon": "img:../../etc"},
		{"name": "x", "url": "http://a", "icon": "img:" + strings.Repeat("a", 64)},
		{"name": "x", "url": "http://a", "groupId": 999},
	} {
		if code, out := h.do(t, "POST", "/api/start/tiles", bad); code != http.StatusBadRequest {
			t.Errorf("accepted %v: %d %v", bad, code, out)
		}
	}
	code, tile := h.do(t, "POST", "/api/start/tiles", map[string]any{"name": "Jellyfin", "url": "http://10.0.0.5:8096", "groupId": gid, "icon": "si:jellyfin", "public": true})
	if code != http.StatusOK || tile["position"].(float64) != 0 {
		t.Fatalf("tile: %d %v", code, tile)
	}
	_, tile2 := h.do(t, "POST", "/api/start/tiles", map[string]any{"name": "Private", "url": "https://admin.lan", "groupId": gid})
	if tile2["position"].(float64) != 1 {
		t.Fatalf("second tile position %v", tile2["position"])
	}

	// Icons: upload a PNG, refuse HTML, serve with a script-proof CSP.
	code, ic := h.do(t, "POST", "/api/start/icons", map[string]any{"data": "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="})
	if code != http.StatusOK || !strings.HasPrefix(ic["icon"].(string), "img:") {
		t.Fatalf("upload: %d %v", code, ic)
	}
	if code, _ := h.do(t, "POST", "/api/start/icons", map[string]any{"data": "PGh0bWw+PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0PjwvaHRtbD4="}); code != http.StatusBadRequest {
		t.Fatalf("html icon accepted: %d", code)
	}
	st, _, hdr := get(t, h.URL+"/api/public/start-icons/"+strings.TrimPrefix(ic["icon"].(string), "img:"), "")
	if st != http.StatusOK || hdr.Get("Content-Type") != "image/png" || !strings.Contains(hdr.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("serve icon: %d %v", st, hdr)
	}

	// Private until turned on; then only public tiles, no server details.
	if st, _, _ := get(t, h.URL+"/api/public/start", ""); st != http.StatusNotFound {
		t.Fatalf("public before turned on: %d", st)
	}
	if code, out := h.do(t, "PUT", "/api/start/settings", map[string]any{"public": false, "domain": "home.example.com"}); code != http.StatusBadRequest {
		t.Fatalf("domain without public: %d %v", code, out)
	}
	if code, out := h.do(t, "PUT", "/api/start/settings", map[string]any{"public": true, "title": "Our home"}); code != http.StatusOK {
		t.Fatalf("settings: %d %v", code, out)
	}
	st, body, _ := get(t, h.URL+"/api/public/start", "")
	if st != http.StatusOK || !strings.Contains(body, "Jellyfin") || strings.Contains(body, "Private") || strings.Contains(body, "admin.lan") || !strings.Contains(body, "Our home") {
		t.Fatalf("public: %d %s", st, body)
	}

	// Reorder and delete the group: tiles stay, ungrouped.
	if code, _ := h.do(t, "PUT", "/api/start/layout", map[string]any{"groups": []int64{gid}, "tiles": []map[string]any{
		{"id": tile2["id"], "groupId": gid, "position": 0}, {"id": tile["id"], "groupId": gid, "position": 1}}}); code != http.StatusNoContent {
		t.Fatalf("layout: %d", code)
	}
	tiles, _ := h.st.StartTiles(ctx)
	if tiles[0].Name != "Private" {
		t.Fatalf("order %+v", tiles)
	}
	if code, _ := h.do(t, "DELETE", "/api/start/groups/"+itoa(gid), nil); code != http.StatusNoContent {
		t.Fatalf("delete group: %d", code)
	}
	tiles, _ = h.st.StartTiles(ctx)
	if len(tiles) != 2 || tiles[0].GroupID != 0 {
		t.Fatalf("tiles after group delete %+v", tiles)
	}

	h.do(t, "POST", "/api/users", map[string]any{"email": "v@example.com", "role": "viewer", "password": "viewer-pass", "mustChangePassword": false})
	v := h.as(t, "v@example.com", "viewer-pass")
	if code, _ := v.do(t, "POST", "/api/start/tiles", map[string]any{"name": "x", "url": "http://a"}); code != http.StatusForbidden {
		t.Fatalf("viewer adds a tile: %d", code)
	}
	if code, out := v.do(t, "GET", "/api/start", nil); code != http.StatusOK || len(out["tiles"].([]any)) != 2 {
		t.Fatalf("viewer reads: %d %v", code, out)
	}
}

func TestStartSuggestionsFromLabels(t *testing.T) {
	h := newTestHub(t)
	h.setup(t)
	ctx := t.Context()
	_ = h.st.EnsureLocalSystem(ctx, "local", "nas")
	cts := []protocol.ContainerStat{
		{DockerID: "1", Name: "jellyfin", State: "running", ImageRef: "lscr.io/linuxserver/jellyfin:latest",
			Labels: map[string]string{"traefik.http.routers.jf.rule": "Host(`media.example.com`)", "traefik.http.routers.jf.tls": "true"}},
		{DockerID: "2", Name: "ha", State: "running", Labels: map[string]string{"homepage.name": "Home Assistant",
			"homepage.href": "https://ha.example.com", "homepage.icon": "home-assistant.png", "homepage.group": "Home", "homepage.description": "Lights"}},
		{DockerID: "3", Name: "postgres", State: "running", Ports: []string{"5432:5432/tcp"}},
		{DockerID: "4", Name: "stopped-app", State: "exited", Labels: map[string]string{"traefik.http.routers.x.rule": "Host(`x.example.com`)"}},
	}
	env, _ := protocol.New(protocol.TypeMetricsContainers, protocol.ContainerMetrics{Containers: cts})
	if err := h.in.Handle(ctx, "local", env); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", h.URL+"/api/start/suggestions", nil)
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var list []tileSuggestion
	_ = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list) != 2 {
		t.Fatalf("suggestions %+v", list)
	}
	by := map[string]tileSuggestion{}
	for _, s := range list {
		by[s.ContainerName] = s
	}
	if j := by["jellyfin"]; j.URL != "https://media.example.com" || j.Name != "Jellyfin" || j.IconHint != "lscr.io/linuxserver/jellyfin:latest" {
		t.Errorf("jellyfin %+v", j)
	}
	if ha := by["ha"]; ha.Name != "Home Assistant" || ha.Group != "Home" || ha.IconHint != "home-assistant.png" || ha.Description != "Lights" {
		t.Errorf("homepage labels %+v", ha)
	}
	// Once added, a container isn't suggested again.
	h.do(t, "POST", "/api/start/tiles", map[string]any{"name": "Jellyfin", "url": "https://media.example.com", "systemId": "local", "containerName": "jellyfin"})
	resp, _ = h.client.Do(req)
	list = nil
	_ = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list) != 1 || list[0].ContainerName != "ha" {
		t.Fatalf("after adding %+v", list)
	}
}
