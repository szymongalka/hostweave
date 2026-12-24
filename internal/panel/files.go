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

// serveFiles answers unknown paths with index.html, because the panel handles routes itself.
func serveFiles(dist fs.FS, w http.ResponseWriter, r *http.Request) {
	if _, err := fs.Stat(dist, "index.html"); err != nil {
		http.Error(w, "This hostweave binary was built without the panel.", http.StatusNotFound)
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
	if asset { // the name contains a content hash
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, dist, name)
}
