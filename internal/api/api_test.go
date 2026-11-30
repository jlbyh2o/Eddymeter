package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/version"
)

func newTestHandler() http.Handler {
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ui")
	})
	return NewHandler(slog.New(slog.DiscardHandler), ui)
}

func do(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHealth(t *testing.T) {
	rec := do(newTestHandler(), http.MethodGet, "/api/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q, want application/json", ct)
	}
	var body healthResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Status != "ok" || body.Version != version.Version {
		t.Errorf("body %+v, want status ok and version %q", body, version.Version)
	}
}

func TestHealthRejectsPost(t *testing.T) {
	rec := do(newTestHandler(), http.MethodPost, "/api/health")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow %q, want %q", allow, "GET, HEAD")
	}
}

func TestUnknownAPIPathIsJSON404(t *testing.T) {
	rec := do(newTestHandler(), http.MethodGet, "/api/nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q, want application/json", ct)
	}
}

func TestOtherPathsGoToUI(t *testing.T) {
	rec := do(newTestHandler(), http.MethodGet, "/explore")
	if rec.Body.String() != "ui" {
		t.Errorf("body %q, want the UI handler's response", rec.Body.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	rec := do(newTestHandler(), http.MethodGet, "/")
	for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if rec.Header().Get(name) == "" {
			t.Errorf("missing %s header", name)
		}
	}
}
