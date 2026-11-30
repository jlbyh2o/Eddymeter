// Package webui serves the single-page web application.
//
// Release builds use the "webui" build tag, which embeds the compiled
// frontend from internal/webui/dist (produced by `mise run web:build`).
// Without the tag, a placeholder page explains how to run the UI, so the Go
// code can be built and tested without building the frontend first.
package webui

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// Handler serves the web UI. Requests for files that exist are served
// directly; any other path returns index.html so the client-side router can
// handle it.
func Handler() http.Handler {
	return newHandler(assets())
}

func newHandler(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" || name == "index.html" || !isFile(fsys, name) {
			serveIndex(w, r, fsys)
			return
		}

		// Vite puts content-hashed build output under assets/, so those
		// files never change and can be cached indefinitely. Other files,
		// such as theme-init.js, keep their names across releases, so they
		// are cached briefly: embedded files have no modification time, so
		// without this the browser would fetch them again on every page
		// load, and theme-init.js blocks the first paint.
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		files.ServeHTTP(w, r)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, fsys fs.FS) {
	index, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		http.Error(w, "web UI is missing index.html", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(index)
}

func isFile(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && !info.IsDir()
}
