package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var webDist embed.FS

func Handler() http.Handler {
	distFS, _ := fs.Sub(webDist, "dist")
	fileServer := http.FileServer(http.FS(distFS))
	return &spaHandler{fs: distFS, fileServer: fileServer}
}

type spaHandler struct {
	fs         fs.FS
	fileServer http.Handler
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	if _, err := fs.Stat(h.fs, path); err != nil {
		// A missing build asset is a real 404. Answering it with index.html
		// made a tab still running a previous build load HTML as a JS module
		// ("error loading dynamically imported module") after a redeploy.
		if strings.HasPrefix(path, "assets/") {
			http.NotFound(w, r)
			return
		}
		// Client-side route: serve the SPA shell.
		path = "index.html"
		r.URL.Path = "/"
	}
	if strings.HasPrefix(path, "assets/") {
		// Vite content-hashes everything under assets/, so it never changes.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else if path == "index.html" {
		// The shell names the current build's chunks; always revalidate it.
		w.Header().Set("Cache-Control", "no-cache")
	}
	h.fileServer.ServeHTTP(w, r)
}
