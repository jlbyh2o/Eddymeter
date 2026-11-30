package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       &fstest.MapFile{Data: []byte("<html>app</html>")},
		"assets/app-1a.js": &fstest.MapFile{Data: []byte("console.log(1)")},
		"favicon.svg":      &fstest.MapFile{Data: []byte("<svg/>")},
	}
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestServesIndexForRootAndClientRoutes(t *testing.T) {
	h := newHandler(testFS())
	for _, target := range []string{"/", "/index.html", "/explore", "/settings/devices/3"} {
		rec := get(t, h, http.MethodGet, target)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d, want 200", target, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "app") {
			t.Errorf("GET %s: body %q does not contain index.html", target, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s: Cache-Control %q, want no-cache", target, got)
		}
	}
}

func TestServesAssetsWithLongCache(t *testing.T) {
	rec := get(t, newHandler(testFS()), http.MethodGet, "/assets/app-1a.js")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("Cache-Control %q, want immutable", got)
	}
}

func TestServesOtherFilesWithShortCache(t *testing.T) {
	rec := get(t, newHandler(testFS()), http.MethodGet, "/favicon.svg")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Errorf("Cache-Control %q, want public, max-age=3600", got)
	}
}

func TestHeadReturnsNoBody(t *testing.T) {
	rec := get(t, newHandler(testFS()), http.MethodHead, "/explore")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD: status %d, body length %d; want 200 and empty", rec.Code, rec.Body.Len())
	}
}

func TestRejectsOtherMethods(t *testing.T) {
	rec := get(t, newHandler(testFS()), http.MethodPost, "/")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d, want 405", rec.Code)
	}
}

func TestPlaceholderOrEmbeddedAssetsHaveIndex(t *testing.T) {
	rec := get(t, Handler(), http.MethodGet, "/")
	if rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
}
