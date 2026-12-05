package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticServesTheAppForClientPages(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<app>"), 0o644)
	os.WriteFile(filepath.Join(dir, "assets", "index-abc.js"), []byte("js"), 0o644)
	os.WriteFile(filepath.Join(dir, "favicon.svg"), []byte("svg"), 0o644)
	h := Static(dir)

	cases := []struct {
		path, body, cache string
		status            int
	}{
		{"/", "<app>", "no-cache", 200},
		{"/leaderboard", "<app>", "no-cache", 200},
		{"/u/ada", "<app>", "no-cache", 200},
		{"/games/0190b3c8-0000-7000-8000-000000000000", "<app>", "no-cache", 200},
		{"/assets/index-abc.js", "js", "immutable", 200},
		{"/favicon.svg", "svg", "", 200},
		{"/assets/gone.js", "", "", 404},
		{"/missing.png", "", "", 404},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		if rec.Code != c.status {
			t.Errorf("%s: status %d, want %d", c.path, rec.Code, c.status)
			continue
		}
		if c.body != "" && rec.Body.String() != c.body {
			t.Errorf("%s: body %q, want %q", c.path, rec.Body.String(), c.body)
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s: Cache-Control %q, want %q", c.path, rec.Header().Get("Cache-Control"), c.cache)
		}
	}
}
