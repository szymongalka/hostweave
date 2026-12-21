// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"io/fs"
	"net/http"
	"strings"

	"hostweave/web"
)

func static(w http.ResponseWriter, r *http.Request) {
	dist, _ := fs.Sub(web.Files, "dist")
	serveFiles(dist, w, r)
}

// serveFiles zamiast nieznanej ścieżki podaje index.html, bo trasy obsługuje sam panel.
func serveFiles(dist fs.FS, w http.ResponseWriter, r *http.Request) {
	if _, err := fs.Stat(dist, "index.html"); err != nil {
		http.Error(w, "Ten plik hostweave zbudowano bez panelu.", http.StatusNotFound)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	asset := strings.HasPrefix(name, "assets/")
	if st, err := fs.Stat(dist, name); err != nil || st.IsDir() {
		if asset {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	w.Header().Set("Cache-Control", "no-cache")
	if asset { // nazwa zawiera skrót treści
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, dist, name)
}
