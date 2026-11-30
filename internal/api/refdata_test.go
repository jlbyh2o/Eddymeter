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
	if asn["name"] != "dbip-asn" || asn["state"] != "offline" || asn["loaded"] != false ||
		asn["checkedAt"] != "2026-11-15T12:00:00Z" || asn["message"] != "no route to host" {
		t.Errorf("dataset 0 = %v", asn)
	}
	if _, ok := asn["updatedAt"]; ok {
		t.Errorf("zero updatedAt was not omitted: %v", asn)
	}
	if ianaStatus := body.Datasets[1]; ianaStatus["version"] != "2026-11-25" || ianaStatus["loaded"] != true {
		t.Errorf("dataset 1 = %v", ianaStatus)
	}

	if rec := c.do(http.MethodPost, "/api/reference-data", "{}"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d, want 405", rec.Code)
	}
	if rec := do(newTestHandler(), http.MethodGet, "/api/reference-data"); rec.Code != http.StatusNotFound {
		t.Errorf("without reference data: status %d, want 404", rec.Code)
	}
}
