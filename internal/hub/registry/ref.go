// Package registry asks container registries (Docker Hub, ghcr.io, private
// ones) for the current digest of an image tag, the way `docker pull` would
// resolve it, without downloading the image.
package registry

import (
	"errors"
	"strings"
)

// DockerHub is the registry host for images without one ("nginx").
const DockerHub = "registry-1.docker.io"

// Ref is a parsed image reference.
type Ref struct {
	Registry string // host[:port], DockerHub for Docker Hub
	Repo     string // library/nginx, linuxserver/plex, owner/app
	Tag      string // latest when omitted
	Digest   string // set when the reference pins a digest
}

// ErrPinned means the reference names a digest, so there is nothing newer
// to look for under it.
var ErrPinned = errors.New("pinned to a digest")

// ParseRef parses references like nginx, nginx:1.27, ghcr.io/o/app:v2,
// localhost:5000/app or app@sha256:….
func ParseRef(s string) (Ref, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "sha256:") || strings.ContainsAny(s, " \t") {
		return Ref{}, errors.New("not an image reference: " + s)
	}
	var r Ref
	if i := strings.Index(s, "@"); i >= 0 {
		s, r.Digest = s[:i], s[i+1:]
	}
	first, rest, hasSlash := strings.Cut(s, "/")
	if hasSlash && (strings.ContainsAny(first, ".:") || first == "localhost") {
		r.Registry, s = first, rest
	} else {
		r.Registry = DockerHub
	}
	if r.Registry == "docker.io" || r.Registry == "index.docker.io" {
		r.Registry = DockerHub
	}
	if i := strings.LastIndex(s, ":"); i >= 0 && !strings.Contains(s[i:], "/") {
		s, r.Tag = s[:i], s[i+1:]
	}
	if r.Tag == "" && r.Digest == "" {
		r.Tag = "latest"
	}
	r.Repo = strings.ToLower(s)
	if r.Repo == "" {
		return Ref{}, errors.New("not an image reference")
	}
	if r.Registry == DockerHub && !strings.Contains(r.Repo, "/") {
		r.Repo = "library/" + r.Repo
	}
	return r, nil
}

// String is the normalised reference, used as the key for checks.
func (r Ref) String() string {
	s := r.Registry + "/" + r.Repo
	if r.Tag != "" {
		s += ":" + r.Tag
	}
	if r.Digest != "" {
		s += "@" + r.Digest
	}
	return s
}

// Short is how people write it: nginx:1.27, linuxserver/plex:latest,
// ghcr.io/o/app:v2.
func (r Ref) Short() string {
	s := r.Repo
	if r.Registry == DockerHub {
		s = strings.TrimPrefix(s, "library/")
	} else {
		s = r.Registry + "/" + s
	}
	if r.Tag != "" {
		s += ":" + r.Tag
	}
	return s
}

// Host is the registry name people configure credentials for: docker.io
// for Docker Hub, otherwise the registry host.
func (r Ref) Host() string {
	if r.Registry == DockerHub {
		return "docker.io"
	}
	return r.Registry
}

// HasDigest reports whether repoDigests (from `docker image inspect`, like
// nginx@sha256:…) contain digest for this repository.
func HasDigest(repoDigests []string, r Ref, digest string) bool {
	for _, d := range repoDigests {
		name, dg, ok := strings.Cut(d, "@")
		if !ok || dg != digest {
			continue
		}
		if p, err := ParseRef(name); err == nil && p.Registry == r.Registry && p.Repo == r.Repo {
			return true
		}
	}
	return false
}

// LocalDigest returns the digest repoDigests hold for this repository, or "".
func LocalDigest(repoDigests []string, r Ref) string {
	for _, d := range repoDigests {
		name, dg, ok := strings.Cut(d, "@")
		if !ok {
			continue
		}
		if p, err := ParseRef(name); err == nil && p.Registry == r.Registry && p.Repo == r.Repo {
			return dg
		}
	}
	return ""
}
