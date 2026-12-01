package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/refdata"
)

// The reference data manager is the ReferenceData used in production.
var _ ReferenceData = (*refdata.Manager)(nil)

type fakeReferenceData []refdata.Status

func (f fakeReferenceData) Status() []refdata.Status { return f }
func (fakeReferenceData) RequestCheck()              {}
func (fakeReferenceData) Checking() bool             { return false }
func (fakeReferenceData) GeoConfig() refdata.GeoConfig {
	return refdata.GeoConfig{Source: refdata.SourceDBIPLite}
}

// checkingReferenceData records check requests.
type checkingReferenceData struct {
	fakeReferenceData
	checking bool
}

func (c *checkingReferenceData) RequestCheck() { c.checking = true }

func (c *checkingReferenceData) Checking() bool { return c.checking }

func TestReferenceDataCheck(t *testing.T) {
	rd := &checkingReferenceData{fakeReferenceData: fakeReferenceData{{Name: refdata.DatasetASN}}}
	h, _ := newTestHandlerWithAuth(nil, WithReferenceData(rd))
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)

	expectStatus(t, viewer.do(http.MethodPost, "/api/reference-data/check", ""), http.StatusForbidden)
	if rd.checking {
		t.Fatal("a viewer started a check")
	}
	rec := admin.do(http.MethodPost, "/api/reference-data/check", "")
	expectStatus(t, rec, http.StatusAccepted)
	if body := decode[referenceDataResponse](t, rec); !body.Checking || len(body.Datasets) != 1 {
		t.Errorf("response = %+v, want checking", body)
	}
	if body := decode[referenceDataResponse](t, viewer.do(http.MethodGet, "/api/reference-data", "")); !body.Checking {
		t.Error("status does not report the check under way")
	}
}

func TestReferenceData(t *testing.T) {
	checked := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	rd := fakeReferenceData{
		{Name: refdata.DatasetASN, Source: "DB-IP Lite", State: refdata.StateOffline, Message: "no route to host", CheckedAt: checked},
		{Name: refdata.DatasetIANA, Source: "IANA", Version: "2026-11-25", Loaded: true, State: refdata.StateOK},
	}
	h, _ := newTestHandlerWithAuth(nil, WithReferenceData(rd))

	if rec := do(h, http.MethodGet, "/api/reference-data"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: status %d, want 401", rec.Code)
	}

	c := &client{t: t, h: h}
	expectStatus(t, c.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","display_name":"Admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	rec := c.do(http.MethodGet, "/api/reference-data", "")
	expectStatus(t, rec, http.StatusOK)
	var body struct {
		Datasets []map[string]any `json:"datasets"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Datasets) != 2 {
		t.Fatalf("datasets = %v", body.Datasets)
	}
	asn := body.Datasets[0]
	if asn["name"] != "asn" || asn["state"] != "offline" || asn["loaded"] != false ||
		asn["checkedAt"] != "2026-11-15T12:00:00Z" {
		t.Errorf("dataset 0 = %v", asn)
	}
	if asn["message"] != "no route to host" {
		t.Errorf("admin: dataset 0 message = %v, want the error", asn["message"])
	}
	if _, ok := asn["updatedAt"]; ok {
		t.Errorf("zero updatedAt was not omitted: %v", asn)
	}
	if ianaStatus := body.Datasets[1]; ianaStatus["version"] != "2026-11-25" || ianaStatus["loaded"] != true {
		t.Errorf("dataset 1 = %v", ianaStatus)
	}

	// Viewers get the same status without error messages, which can reveal
	// internal network details.
	expectStatus(t, c.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer := &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	rec = viewer.do(http.MethodGet, "/api/reference-data", "")
	expectStatus(t, rec, http.StatusOK)
	viewerBody := decode[struct {
		Datasets []map[string]any `json:"datasets"`
	}](t, rec)
	if len(viewerBody.Datasets) != 2 || viewerBody.Datasets[0]["state"] != "offline" {
		t.Fatalf("viewer: datasets = %v", viewerBody.Datasets)
	}
	if _, ok := viewerBody.Datasets[0]["message"]; ok {
		t.Errorf("viewer: error message was not withheld: %v", viewerBody.Datasets[0])
	}

	if rec := c.do(http.MethodPost, "/api/reference-data", "{}"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d, want 405", rec.Code)
	}
	if rec := do(newTestHandler(), http.MethodGet, "/api/reference-data"); rec.Code != http.StatusNotFound {
		t.Errorf("without reference data: status %d, want 404", rec.Code)
	}
}
