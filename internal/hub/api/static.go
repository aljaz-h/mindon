package api

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

const notBuilt = `<!doctype html><meta charset="utf-8"><title>Mindon</title>
<body style="background:#0a0a0b;color:#f4f4f5;font-family:system-ui;padding:3rem">
<h1>Mindon is running</h1><p>The web app was not built into this binary. Run <code>make web</code> and rebuild.</p>`

func init() {
	// Not in Go's built-in table; browsers want it for the PWA manifest.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// static serves the embedded single-page app. Unknown paths get index.html
// so client-side routes work on reload.
func (s *Server) static() http.Handler {
	var files http.Handler
	if s.Web != nil {
		files = http.FileServerFS(s.Web)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Web == nil {
			serveNotBuilt(w)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p != "" && p != "index.html" {
			if fi, err := fs.Stat(s.Web, p); err == nil && !fi.IsDir() {
				if p == "sw.js" {
					w.Header().Set("Cache-Control", "no-cache") // the push service worker must update with the hub
				}
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.Web, "index.html")
		if err != nil {
			serveNotBuilt(w)
			return
		}
		// A status page on its own domain: the app renders only that page.
		if page, err := s.Store.StatusPageByDomain(r.Context(), requestHost(r)); err == nil {
			index = []byte(strings.Replace(string(index), "</head>", statusMeta(page.Slug)+"</head>", 1))
		} else if s.startDomain(r.Context(), requestHost(r)) {
			// The public start page on its own domain.
			index = []byte(strings.Replace(string(index), "</head>", startMeta()+"</head>", 1))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

func serveNotBuilt(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(notBuilt))
}
