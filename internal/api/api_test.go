package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/auth/authtest"
	"github.com/jlbyh2o/Flowalyzer/internal/secrets"
	"github.com/jlbyh2o/Flowalyzer/internal/version"
)

func newTestHandler() http.Handler {
	return newTestHandlerWithChecks(nil)
}

func newTestHandlerWithChecks(checks map[string]HealthCheck) http.Handler {
	h, _ := newTestHandlerWithAuth(checks)
	return h
}

func newTestHandlerWithAuth(checks map[string]HealthCheck, opts ...Option) (http.Handler, *auth.Service) {
	return newTestHandlerWithClock(time.Now, checks, opts...)
}

// newTestHandlerWithClock is newTestHandlerWithAuth with a clock for the
// auth service, for tests of time-based codes.
func newTestHandlerWithClock(now func() time.Time, checks map[string]HealthCheck, opts ...Option) (http.Handler, *auth.Service) {
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ui")
	})
	box, err := secrets.NewBox(make([]byte, 32))
	if err != nil {
		panic(err)
	}
	authn, err := auth.NewService(authtest.NewStore(), auth.Options{Params: authtest.FastParams, Secrets: box, Now: now})
	if err != nil {
		panic(err)
	}
	return NewHandler(slog.New(slog.DiscardHandler), ui, checks, authn, opts...), authn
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

func TestHealthReportsComponents(t *testing.T) {
	ok := func(context.Context) error { return nil }
	down := func(context.Context) error { return errors.New("connection refused") }

	rec := do(newTestHandlerWithChecks(map[string]HealthCheck{"postgres": ok, "clickhouse": ok}),
		http.MethodGet, "/api/health")
	if rec.Code != http.StatusOK {
		t.Errorf("all healthy: status %d, want 200", rec.Code)
	}

	rec = do(newTestHandlerWithChecks(map[string]HealthCheck{"postgres": ok, "clickhouse": down}),
		http.MethodGet, "/api/health")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("one down: status %d, want 503", rec.Code)
	}
	var body healthResponse
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Status != "unavailable" || body.Components["clickhouse"] != "unavailable" || body.Components["postgres"] != "ok" {
		t.Errorf("body %+v, want clickhouse unavailable and postgres ok", body)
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
