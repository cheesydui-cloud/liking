package server

import (
	"io/fs"
	"net/http"
	"strings"

	"liking/web"
)

// isFileLikePath reports whether the last path segment names a file
// (carries an extension), as opposed to an extensionless SPA route.
func isFileLikePath(p string) bool {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	return strings.Contains(p, ".")
}

func spaHandler() http.Handler {
	dist, err := fs.Sub(web.Assets, "dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "ui not built", http.StatusServiceUnavailable)
		})
	}
	files := http.FileServerFS(dist)
	index, _ := fs.ReadFile(dist, "index.html")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(dist, p); err == nil {
			if strings.HasPrefix(p, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if p == "index.html" || p == "theme-boot.js" || strings.HasSuffix(p, ".svg") {
				w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			}
			files.ServeHTTP(w, r)
			return
		}
		// A missing file-like path (hashed chunk under assets/, favicon, …)
		// must be a real 404, never the SPA shell: after an upgrade renames
		// chunks, a stale tab asking for the old name would otherwise get
		// 200 + HTML and die with "Failed to fetch dynamically imported
		// module", indistinguishable from a corrupt deploy. Only
		// extensionless paths are client-side routes and fall back to the
		// shell.
		if isFileLikePath(p) {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Write(index)
	})
}
