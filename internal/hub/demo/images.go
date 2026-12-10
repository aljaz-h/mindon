package demo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/aljaz-h/mindon/internal/hub/registry"
)

// staleImages are demo images whose registry tag has moved on, with the
// version the container runs and the one the registry now has.
var staleImages = map[string][2]string{
	"ghcr.io/immich-app/immich-server:v1.124":       {"1.124.0", "1.124.2"},
	"jellyfin/jellyfin:10.10":                       {"10.10.3", "10.10.5"},
	"nextcloud:30-apache":                           {"30.0.2", "30.0.4"},
	"traefik:v3.2":                                  {"3.2.1", "3.2.3"},
	"ghcr.io/home-assistant/home-assistant:2024.12": {"2024.12.1", "2024.12.5"},
	"vaultwarden/server:1.32":                       {"1.32.5", "1.32.7"},
}

// localImages were built on the host, so there is no registry to ask.
var localImages = map[string]bool{"ghcr.io/me/api:1.8.0": true}

func fakeDigest(kind, image string) string {
	sum := sha256.Sum256([]byte(kind + ":" + image))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// imageFields fills a demo container's image reference, local digest and
// version label; updated means the container was recreated from the newer image.
func imageFields(image string, updated bool) (id string, repoDigests []string, version string) {
	id = fakeDigest("id", image)
	if updated {
		id = fakeDigest("id-new", image)
	}
	if localImages[image] {
		return id, nil, ""
	}
	repo, _, _ := strings.Cut(image, "@")
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	canon := canonical(image)
	digest := fakeDigest("local", canon)
	if v, ok := stale(canon); ok {
		version = v[0]
		if updated {
			digest, version = fakeDigest("remote", canon), v[1]
		}
	}
	return id, []string{repo + "@" + digest}, version
}

// Registry answers image update checks for the demo without the network.
type Registry struct{}

// Digest returns the tag's "current" digest: newer than the container's
// for the stale images, the same otherwise.
func (Registry) Digest(_ context.Context, r registry.Ref) (string, error) {
	if _, ok := stale(r.String()); ok {
		return fakeDigest("remote", r.String()), nil
	}
	return fakeDigest("local", r.String()), nil
}

// Version returns the newer version label for stale images.
func (Registry) Version(_ context.Context, r registry.Ref, _, _ string) (string, error) {
	if v, ok := stale(r.String()); ok {
		return v[1], nil
	}
	return "", nil
}

// canonical spells an image the way parsed references do.
func canonical(image string) string {
	if r, err := registry.ParseRef(image); err == nil {
		return r.String()
	}
	return image
}

func stale(canon string) ([2]string, bool) {
	for image, v := range staleImages {
		if canonical(image) == canon {
			return v, true
		}
	}
	return [2]string{}, false
}
