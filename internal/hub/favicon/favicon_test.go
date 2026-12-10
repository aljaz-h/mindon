package favicon

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A 1x1 PNG.
var png1, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")

func TestCheck(t *testing.T) {
	if ic, err := Check(png1); err != nil || ic.Mime != "image/png" || len(ic.ID) != 64 {
		t.Fatalf("png: %+v %v", ic, err)
	}
	if ic, err := Check([]byte("\ufeff<?xml version=\"1.0\"?>\n<svg xmlns=\"http://www.w3.org/2000/svg\"/>")); err != nil || ic.Mime != "image/svg+xml" {
		t.Fatalf("svg: %+v %v", ic, err)
	}
	for _, bad := range [][]byte{nil, []byte("<html><body>hi</body></html>"), []byte("<?xml version=\"1.0\"?><feed/>"), make([]byte, MaxIcon+1)} {
		if _, err := Check(bad); err == nil {
			t.Errorf("accepted %q", bad[:min(len(bad), 20)])
		}
	}
}

func TestFetchPrefersDeclaredLargestIcon(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`<html><head>
			<link rel="icon" href="/small.png" sizes="16x16">
			<link rel='apple-touch-icon' href='img/touch.png'>
			<link rel="mask-icon" href="/mask.svg">
			<link rel="stylesheet" href="/x.css">
		</head></html>`))
	})
	mux.HandleFunc("/img/touch.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(png1) })
	mux.HandleFunc("/small.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("not an image")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ic, err := New().Fetch(context.Background(), srv.URL+"/")
	if err != nil || ic.Mime != "image/png" {
		t.Fatalf("fetch: %+v %v", ic, err)
	}
}

func TestFetchFallsBackToFaviconAndRefusesMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			_, _ = w.Write(png1)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	if _, err := New().Fetch(context.Background(), srv.URL+"/app/"); err != nil {
		t.Fatalf("fallback: %v", err)
	}
	if _, err := New().Fetch(context.Background(), "http://169.254.169.254/"); err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatalf("metadata: %v", err)
	}
	if _, err := New().Fetch(context.Background(), "file:///etc/passwd"); err == nil {
		t.Fatal("file URL accepted")
	}
}
