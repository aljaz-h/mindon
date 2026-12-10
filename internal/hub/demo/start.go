package demo

import (
	"context"
	"errors"
	"fmt"

	"github.com/aljaz-h/mindon/internal/hub/store"
)

// demoTiles is the start page a demo hub opens with. Tiles link to the
// demo's containers and monitors, so they show live status.
var demoTiles = []struct {
	group, name, url, desc, icon, system, ctr, monitor string
}{
	{"Home", "Photos", "https://photos.example.com", "Immich", "si:immich", "demo-nas-01", "immich-server", "Photos"},
	{"Home", "Nextcloud", "https://cloud.example.com", "Files and calendars", "si:nextcloud", "demo-nas-01", "nextcloud", "Nextcloud"},
	{"Home", "Home Assistant", "http://192.168.1.20:8123", "", "si:homeassistant", "demo-nas-01", "homeassistant", ""},
	{"Home", "Paperless", "http://192.168.1.20:8000", "Documents", "si:paperlessngx", "demo-nas-01", "paperless", ""},
	{"Home", "Pi-hole", "http://192.168.1.41/admin", "DNS for the house", "si:pihole", "demo-pi-garage", "pihole", ""},
	{"Media", "Jellyfin", "http://192.168.1.30:8096", "Movies and shows", "si:jellyfin", "demo-media-box", "jellyfin", "Jellyfin"},
	{"Media", "Jellyseerr", "http://192.168.1.30:5055", "Requests", "", "demo-media-box", "jellyseerr", ""},
	{"Media", "Sonarr", "http://192.168.1.30:8989", "", "", "demo-media-box", "sonarr", ""},
	{"Media", "Radarr", "http://192.168.1.30:7878", "", "", "demo-media-box", "radarr", ""},
	{"Public", "API", "https://api.example.com", "Production API", "", "demo-nas-01", "api", "API"},
	{"Public", "Vaultwarden", "https://vault.example.com", "Passwords", "si:vaultwarden", "demo-vps-fra-1", "vaultwarden", "Vaultwarden"},
	{"Public", "Blog", "https://blog.example.com", "Ghost", "si:ghost", "demo-vps-fra-1", "blog", ""},
	{"Lab", "Open WebUI", "http://192.168.1.50:3000", "Chat with local models", "", "demo-gpu-node", "open-webui", ""},
	{"Lab", "Gitea", "http://192.168.1.20:3001", "Code", "si:gitea", "demo-nas-01", "gitea", ""},
}

func (d *Demo) seedStart(ctx context.Context) error {
	if _, err := d.st.GetKV(ctx, "demo_start_seeded"); !errors.Is(err, store.ErrNotFound) {
		return err
	}
	mons, err := d.st.Monitors(ctx)
	if err != nil {
		return err
	}
	monID := map[string]int64{}
	for _, m := range mons {
		monID[m.Name] = m.ID
	}
	groups := map[string]int64{}
	for _, t := range demoTiles {
		if _, ok := groups[t.group]; !ok {
			g, err := d.st.SaveStartGroup(ctx, store.StartGroup{Name: t.group})
			if err != nil {
				return fmt.Errorf("group %s: %w", t.group, err)
			}
			groups[t.group] = g.ID
		}
		tile := store.StartTile{GroupID: groups[t.group], Name: t.name, URL: t.url, Description: t.desc, Icon: t.icon,
			SystemID: t.system, ContainerName: t.ctr, MonitorID: monID[t.monitor], Public: true}
		if _, err := d.st.SaveStartTile(ctx, tile); err != nil {
			return fmt.Errorf("tile %s: %w", t.name, err)
		}
	}
	return d.st.SetKV(ctx, "demo_start_seeded", "1")
}
