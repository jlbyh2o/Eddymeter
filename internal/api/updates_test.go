package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/updates"
)

// setupWithOptions returns signed-in admin and viewer clients for a handler
// with opts.
func setupWithOptions(t *testing.T, opts ...Option) (admin, viewer *client) {
	t.Helper()
	h, _ := newTestHandlerWithAuth(nil, opts...)
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return admin, viewer
}

func TestUpdatesAPI(t *testing.T) {
	st := updates.Status{Enabled: true, Current: "1.2.3"}
	admin, viewer := setupWithOptions(t, WithUpdates(func() updates.Status { return st }))
	anon := &client{t: t, h: admin.h}
	expectStatus(t, anon.do(http.MethodGet, "/api/updates", ""), http.StatusUnauthorized)
	// Viewers aren't told about updates.
	expectStatus(t, viewer.do(http.MethodGet, "/api/updates", ""), http.StatusForbidden)

	// Before a check.
	rec := admin.do(http.MethodGet, "/api/updates", "")
	expectStatus(t, rec, http.StatusOK)
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if raw["latest_release"] != nil || raw["checked_at"] != nil || raw["update_available"] != false ||
		raw["current_version"] != "1.2.3" || raw["enabled"] != true {
		t.Errorf("status before a check = %v", raw)
	}

	// With a newer release.
	checked := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	published := time.Date(2026, 11, 20, 15, 4, 5, 0, time.UTC)
	st = updates.Status{
		Enabled: true, Current: "1.2.3", UpdateAvailable: true, CheckedAt: checked,
		Latest: &updates.Release{Version: "1.3.0", Tag: "v1.3.0",
			URL: "https://github.com/jlbyh2o/Flowalyzer/releases/tag/v1.3.0", PublishedAt: published},
	}
	got := decode[updateStatusJSON](t, admin.do(http.MethodGet, "/api/updates", ""))
	if !got.UpdateAvailable || got.LatestRelease == nil || got.LatestRelease.Version != "1.3.0" ||
		got.LatestRelease.Tag != "v1.3.0" || got.LatestRelease.URL != st.Latest.URL ||
		got.LatestRelease.PublishedAt == nil || !got.LatestRelease.PublishedAt.Equal(published) ||
		got.CheckedAt == nil || !got.CheckedAt.Equal(checked) {
		t.Errorf("status = %+v, latest %+v", got, got.LatestRelease)
	}
}
