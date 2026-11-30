package api

import (
	"net/http"

	"github.com/jlbyh2o/Flowalyzer/internal/refdata"
)

// Option adds optional endpoints to the API.
type Option func(*router)

// ReferenceData reports the status of the reference datasets.
// *refdata.Manager implements it.
type ReferenceData interface {
	Status() []refdata.Status
}

type referenceDataResponse struct {
	Datasets []refdata.Status `json:"datasets"`
}

// WithReferenceData adds GET /api/reference-data, which reports whether the
// AS, country, and IANA datasets are loaded, their versions, and the outcome
// of the last update check. The UI uses it to tell users when a feature
// needs internet access. Any signed-in user can read it.
func WithReferenceData(rd ReferenceData) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/reference-data", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, referenceDataResponse{Datasets: rd.Status()})
		})
	}
}
