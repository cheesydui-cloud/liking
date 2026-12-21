package server

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liking/web"
)

// A chunk renamed by an upgrade must answer a real 404, not the SPA shell:
// a stale tab asking for the old hashed name otherwise receives 200 + HTML
// and dies with "Failed to fetch dynamically imported module".
func TestSPAHandlerMissingAssetIs404(t *testing.T) {
	h := spaHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/Nodes-missing0000.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "<!DOCTYPE html>") {
		t.Fatal("missing asset returned the SPA shell")
	}
}

func TestSPAHandlerRouteFallsBackToShell(t *testing.T) {
	h := spaHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nodes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("route status = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Fatalf("shell Cache-Control = %q, want no-cache", cc)
	}
}

func TestSPAHandlerExistingAssetImmutable(t *testing.T) {
	dist, err := fs.Sub(web.Assets, "dist")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(dist, "assets")
	if err != nil || len(entries) == 0 {
		t.Fatalf("no built assets to test against (err=%v)", err)
	}
	name := ""
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".js") {
			name = e.Name()
			break
		}
	}
	if name == "" {
		t.Fatal("no .js asset in dist")
	}
	h := spaHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/"+name, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("existing asset status = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("asset Cache-Control = %q, want immutable", cc)
	}
}

func TestIsFileLikePath(t *testing.T) {
	for p, want := range map[string]bool{
		"assets/Nodes-abc.js":  true,
		"favicon.svg":          true,
		"theme-boot.js":        true,
		"nodes":                false,
		"my/settings":          false,
		"settings":             false,
		"assets/":              false,
		"foo.bar/baz":          false,
		"foo/baz.qux":          true,
	} {
		if got := isFileLikePath(p); got != want {
			t.Errorf("isFileLikePath(%q) = %v, want %v", p, got, want)
		}
	}
}
