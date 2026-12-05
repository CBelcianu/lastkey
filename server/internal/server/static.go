package server

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Static serves the built web client from dir. The client has its own pages
// (/leaderboard, /u/ada, ...), so a path that isn't a file and has no file
// extension gets index.html; a missing asset is still a 404.
//
// Vite names built assets by content hash, so /assets/ may be cached for
// good; index.html must be checked every time, or a deploy would leave
// players on old assets.
func Static(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	index := filepath.Join(dir, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.URL.Path)
		if strings.HasPrefix(p, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			files.ServeHTTP(w, r)
			return
		}
		if p != "/" && path.Ext(p) != "" {
			files.ServeHTTP(w, r)
			return
		}
		if st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err == nil && !st.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, index)
	})
}
