package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestSPA_MissingAssetIs404(t *testing.T) {
	rec := get(t, "/assets/Activity-doesnotexist.js")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404 for a missing build asset, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "<!doctype html") {
		t.Fatal("missing asset must not be answered with the SPA shell")
	}
}

func TestSPA_ClientRouteServesShellUncached(t *testing.T) {
	for _, p := range []string{"/", "/findings", "/engagements"} {
		rec := get(t, p)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: want 200, got %d", p, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: want Cache-Control no-cache, got %q", p, cc)
		}
	}
}

func TestSPA_ExistingAssetIsImmutable(t *testing.T) {
	distFS, _ := fs.Sub(webDist, "dist")
	entries, err := fs.ReadDir(distFS, "assets")
	if err != nil || len(entries) == 0 {
		t.Skip("no built assets in web/dist")
	}
	rec := get(t, "/assets/"+entries[0].Name())
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("want immutable caching, got %q", cc)
	}
}
