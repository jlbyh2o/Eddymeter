package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/refdata"
	"github.com/jlbyh2o/Eddymeter/internal/secrets"
	"github.com/jlbyh2o/Eddymeter/internal/settings"
	"github.com/jlbyh2o/Eddymeter/internal/settings/settingstest"
)

// setupSettings returns signed-in admin and viewer clients for a handler
// with the settings API, and the settings service.
func setupSettings(t *testing.T, info ServerInfo, extra ...Option) (admin, viewer *client, svc *settings.Service) {
	t.Helper()
	box, err := secrets.NewBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	svc = settings.New(settings.Options{Store: settingstest.NewStore(), Secrets: box, Logger: slog.New(slog.DiscardHandler)})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	h, _ := newTestHandlerWithAuth(nil, append(extra, WithSettings(slog.New(slog.DiscardHandler), svc, info))...)
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return admin, viewer, svc
}

func TestSettingsAccess(t *testing.T) {
	admin, viewer, _ := setupSettings(t, ServerInfo{})
	anon := &client{t: t, h: admin.h}
	expectStatus(t, anon.do(http.MethodGet, "/api/settings", ""), http.StatusUnauthorized)

	// Viewers can read the settings but change nothing.
	body := decode[settingsResponse](t, viewer.do(http.MethodGet, "/api/settings", ""))
	if body.Settings.Retention.FlowDays != 30 {
		t.Errorf("viewer: settings = %+v", body.Settings)
	}
	for path, payload := range map[string]string{
		"/api/settings/organization":   `{"name":"X","time_zone":"UTC"}`,
		"/api/settings/retention":      `{"flow_days":7}`,
		"/api/settings/collection":     `{"listen_addrs":["9995"]}`,
		"/api/settings/reference-data": `{"geo_source":"dbip-lite"}`,
		"/api/settings/export":         `{"raw_row_cap":5000}`,
		"/api/settings/updates":        `{"check":false}`,
	} {
		expectStatus(t, viewer.do(http.MethodPut, path, payload), http.StatusForbidden)
		expectStatus(t, anon.do(http.MethodPut, path, payload), http.StatusUnauthorized)
		expectStatus(t, admin.do(http.MethodPut, path, payload), http.StatusOK)
		expectStatus(t, admin.do(http.MethodPost, path, payload), http.StatusMethodNotAllowed)
	}
}

func TestSettingsAPI(t *testing.T) {
	info := ServerInfo{
		HTTPSAddr:     ":8443",
		HTTPAddr:      ":8080",
		FlowListening: func() []string { return []string{"[::]:2055", "[::]:4739"} },
		FlowListenProblems: func() []string {
			return []string{"UDP port 6343 is already in use by another program."}
		},
	}
	admin, viewer, svc := setupSettings(t, info)

	body := decode[settingsResponse](t, admin.do(http.MethodGet, "/api/settings", ""))
	if !slices.Equal(body.Settings.Collection.ListenAddrs, []string{":2055", ":4739"}) ||
		body.Settings.Export.RawRowCap != 1_000_000 || body.Settings.ReferenceData.GeoSource != "dbip-lite" {
		t.Errorf("default settings = %+v", body.Settings)
	}
	if body.Limits.MaxFlowRetentionDays != 365 || body.Limits.MaxHourlyRetentionDays != 3650 ||
		body.Limits.MinHourlyRetentionDays != 7 || len(body.Limits.GeoSources) != 4 {
		t.Errorf("limits = %+v", body.Limits)
	}
	s := body.Server
	if s.HTTPSAddr != ":8443" || s.HTTPAddr != ":8080" || s.FlowAddrsEnv != "EDDYMETER_FLOW_ADDRS" ||
		s.FlowAddrsOverride != nil || !slices.Equal(s.FlowListening, []string{"[::]:2055", "[::]:4739"}) ||
		!slices.Equal(s.FlowListenProblems, []string{"UDP port 6343 is already in use by another program."}) {
		t.Errorf("server = %+v", s)
	}

	// A change returns the new settings, and everyone sees it.
	rec := admin.do(http.MethodPut, "/api/settings/organization", `{"name":" Example ","time_zone":"Europe/Berlin"}`)
	expectStatus(t, rec, http.StatusOK)
	if got := decode[settingsResponse](t, rec).Settings.Organization; got.Name != "Example" || got.TimeZone != "Europe/Berlin" {
		t.Errorf("organization = %+v", got)
	}
	if got := decode[settingsResponse](t, viewer.do(http.MethodGet, "/api/settings", "")).Settings.Organization; got.TimeZone != "Europe/Berlin" {
		t.Errorf("viewer sees organization %+v", got)
	}

	// The sFlow ports are set with the others; leaving them out keeps them.
	rec = admin.do(http.MethodPut, "/api/settings/collection", `{"listen_addrs":["2055"],"sflow_listen_addrs":["6400"]}`)
	expectStatus(t, rec, http.StatusOK)
	rec = admin.do(http.MethodPut, "/api/settings/collection", `{"listen_addrs":["2056"]}`)
	expectStatus(t, rec, http.StatusOK)
	if got := decode[settingsResponse](t, rec).Settings.Collection; !slices.Equal(got.ListenAddrs, []string{":2056"}) ||
		!slices.Equal(got.SFlowListenAddrs, []string{":6400"}) {
		t.Errorf("collection = %+v", got)
	}

	// Invalid input gets a message per field.
	rec = admin.do(http.MethodPut, "/api/settings/organization", `{"name":"Example","time_zone":"Nowhere"}`)
	expectStatus(t, rec, http.StatusBadRequest)
	errBody := decode[settingsErrorResponse](t, rec)
	if errBody.Fields["time_zone"] == "" || errBody.Error != errBody.Fields["time_zone"] {
		t.Errorf("error = %+v, want a time_zone message", errBody)
	}
	rec = admin.do(http.MethodPut, "/api/settings/collection", `{"listen_addrs":["2055","2055"]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if decode[settingsErrorResponse](t, rec).Fields["listen_addrs"] == "" {
		t.Error("a repeated port was not reported on listen_addrs")
	}
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/retention", `{"flow_days":366}`), http.StatusBadRequest)
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/retention", `{"flow_days":"30"}`), http.StatusBadRequest)
	if svc.Get().Retention.FlowDays != 30 {
		t.Error("a rejected change was kept")
	}
}

func TestSettingsApplyErrors(t *testing.T) {
	admin, _, svc := setupSettings(t, ServerInfo{})
	svc.AddApplier(func(_ context.Context, old, next settings.Settings) error {
		if !slices.Equal(old.Collection.ListenAddrs, next.Collection.ListenAddrs) {
			return settings.FieldError("listen_addrs", "UDP port 9995 is already in use by another program.")
		}
		if old.Retention != next.Retention {
			return errors.New("ClickHouse is unavailable")
		}
		return nil
	})

	rec := admin.do(http.MethodPut, "/api/settings/collection", `{"listen_addrs":["9995"]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if got := decode[settingsErrorResponse](t, rec); got.Fields["listen_addrs"] != "UDP port 9995 is already in use by another program." {
		t.Errorf("error = %+v", got)
	}

	rec = admin.do(http.MethodPut, "/api/settings/retention", `{"flow_days":7}`)
	expectStatus(t, rec, http.StatusInternalServerError)
	if got := decode[errorResponse](t, rec); got.Error != "could not apply the change: ClickHouse is unavailable" {
		t.Errorf("error = %+v", got)
	}
	if got := svc.Get(); got.Retention.FlowDays != 30 || got.Collection.ListenAddrs[0] != ":2055" {
		t.Errorf("failed changes were kept: %+v", got)
	}
}

func TestSettingsShowOverriddenListenAddrs(t *testing.T) {
	admin, _, _ := setupSettings(t, ServerInfo{FlowAddrsOverride: []string{"127.0.0.1:9995"}})
	body := decode[settingsResponse](t, admin.do(http.MethodGet, "/api/settings", ""))
	if !slices.Equal(body.Server.FlowAddrsOverride, []string{"127.0.0.1:9995"}) {
		t.Errorf("override = %v", body.Server.FlowAddrsOverride)
	}
	if body.Server.FlowListening == nil || body.Server.FlowListenProblems == nil {
		t.Error("flow_listening or flow_listen_problems is null, want an empty list")
	}
}

func TestSettingsCollectionSaveRetriesFailedPorts(t *testing.T) {
	retries := 0
	admin, _, _ := setupSettings(t, ServerInfo{RetryFlowListen: func() { retries++ }})

	// Saving retries, even when nothing changed.
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/collection", `{"listen_addrs":["2055","4739"]}`), http.StatusOK)
	if retries != 1 {
		t.Errorf("retries after an unchanged save = %d, want 1", retries)
	}
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/collection", `{"listen_addrs":["2056"]}`), http.StatusOK)
	if retries != 2 {
		t.Errorf("retries after a change = %d, want 2", retries)
	}
	// A rejected change doesn't.
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/collection", `{"listen_addrs":["2055","2055"]}`), http.StatusBadRequest)
	// Other sections don't either.
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/organization", `{"name":"Example"}`), http.StatusOK)
	if retries != 2 {
		t.Errorf("retries = %d, want 2", retries)
	}
}

func TestSettingsUpdatesKeepsAMissingField(t *testing.T) {
	admin, _, svc := setupSettings(t, ServerInfo{})
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/updates", `{}`), http.StatusOK)
	if !svc.Get().Updates.Check {
		t.Error("a request without check turned the update check off")
	}
	rec := admin.do(http.MethodPut, "/api/settings/updates", `{"check":false}`)
	expectStatus(t, rec, http.StatusOK)
	if decode[settingsResponse](t, rec).Settings.Updates.Check || svc.Get().Updates.Check {
		t.Error("the update check is still on")
	}
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/updates", `{"check":"yes"}`), http.StatusBadRequest)
}

func TestReferenceDataSettingsAPI(t *testing.T) {
	var tested []settings.ReferenceData
	info := ServerInfo{
		TestGeoCredentials: func(_ context.Context, rd settings.ReferenceData) error {
			tested = append(tested, rd)
			switch rd.IPinfoToken {
			case "badtoken":
				return fmt.Errorf("wrapped: %w", refdata.ErrRejected)
			case "offline":
				return errors.New("dial tcp: no route to host")
			}
			return nil
		},
	}
	admin, viewer, svc := setupSettings(t, info)

	// The secrets are saved but never returned.
	rec := admin.do(http.MethodPut, "/api/settings/reference-data",
		`{"geo_source":"maxmind-geolite","maxmind_account_id":"123456","maxmind_license_key":"secret_key"}`)
	expectStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "secret_key") ||
		!strings.Contains(rec.Body.String(), `"maxmind_license_key_set":true`) ||
		!strings.Contains(rec.Body.String(), `"ipinfo_token_set":false`) {
		t.Errorf("response = %s", rec.Body)
	}
	if got := svc.Get().ReferenceData.MaxMindLicenseKey; got != "secret_key" {
		t.Errorf("saved key = %q", got)
	}
	if body := viewer.do(http.MethodGet, "/api/settings", "").Body.String(); strings.Contains(body, "secret_key") {
		t.Errorf("settings reveal the key: %s", body)
	}

	// Leaving the key out keeps it.
	expectStatus(t, admin.do(http.MethodPut, "/api/settings/reference-data",
		`{"geo_source":"maxmind-geolite","maxmind_account_id":"654321"}`), http.StatusOK)
	if got := svc.Get().ReferenceData; got.MaxMindLicenseKey != "secret_key" || got.MaxMindAccountID != "654321" {
		t.Errorf("saved = %+v", got)
	}

	// A source without its credentials is rejected per field.
	rec = admin.do(http.MethodPut, "/api/settings/reference-data", `{"geo_source":"ipinfo-lite"}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if body := decode[settingsErrorResponse](t, rec); body.Fields["ipinfo_token"] == "" {
		t.Errorf("error = %+v", body)
	}

	// Testing uses the saved key when none is given, and saves nothing.
	rec = admin.do(http.MethodPost, "/api/settings/reference-data/test", `{"geo_source":"maxmind-geolite"}`)
	expectStatus(t, rec, http.StatusOK)
	if body := decode[credentialTestResponse](t, rec); !body.OK {
		t.Errorf("test = %+v", body)
	}
	if len(tested) != 1 || tested[0].MaxMindLicenseKey != "secret_key" || tested[0].MaxMindAccountID != "654321" {
		t.Errorf("tested = %+v", tested)
	}
	rec = admin.do(http.MethodPost, "/api/settings/reference-data/test", `{"geo_source":"ipinfo-lite","ipinfo_token":"badtoken"}`)
	if body := decode[credentialTestResponse](t, rec); body.OK || !body.Rejected || body.Message == "" {
		t.Errorf("test with a bad token = %+v", body)
	}
	rec = admin.do(http.MethodPost, "/api/settings/reference-data/test", `{"geo_source":"ipinfo-lite","ipinfo_token":"offline"}`)
	if body := decode[credentialTestResponse](t, rec); body.OK || body.Rejected || !strings.Contains(body.Message, "no route") {
		t.Errorf("test while offline = %+v", body)
	}
	expectStatus(t, admin.do(http.MethodPost, "/api/settings/reference-data/test", `{"geo_source":"ipinfo-lite"}`), http.StatusBadRequest)
	if got := svc.Get().ReferenceData; got.GeoSource != "maxmind-geolite" || got.IPinfoToken != "" {
		t.Errorf("testing changed the settings: %+v", got)
	}
	expectStatus(t, viewer.do(http.MethodPost, "/api/settings/reference-data/test", `{"geo_source":"dbip-lite"}`), http.StatusForbidden)

	// The IP2Location token is saved but never returned either.
	rec = admin.do(http.MethodPut, "/api/settings/reference-data",
		`{"geo_source":"ip2location-lite","ip2location_token":"Secret2Token"}`)
	expectStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "Secret2Token") ||
		!strings.Contains(rec.Body.String(), `"ip2location_token_set":true`) {
		t.Errorf("response = %s", rec.Body)
	}
	if got := svc.Get().ReferenceData; got.IP2LocationToken != "Secret2Token" || got.MaxMindLicenseKey != "" {
		t.Errorf("saved = %+v", got)
	}
}

func TestSettingsChangesHideReferenceDataSecrets(t *testing.T) {
	old := settings.Defaults()
	next := old
	next.ReferenceData = settings.ReferenceData{
		GeoSource: settings.GeoSourceMaxMind, MaxMindAccountID: "123456", MaxMindLicenseKey: "secret_key",
	}
	got := strings.Join(settingsChanges(old, next), "; ")
	if strings.Contains(got, "secret_key") || !strings.Contains(got, "maxmind_license_key_set changed") ||
		!strings.Contains(got, "maxmind_account_id") {
		t.Errorf("changes = %q", got)
	}
}
