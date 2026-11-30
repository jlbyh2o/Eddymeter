package api

import (
	"net/http"
	"slices"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata"
)

// Option adds optional endpoints to the API.
type Option func(*router)

// ReferenceData reports the status of the reference datasets and checks
// for updates on request. *refdata.Manager implements it.
type ReferenceData interface {
	Status() []refdata.Status
	// RequestCheck starts a check for newer data in the background.
	RequestCheck()
	// Checking reports whether a check is under way.
	Checking() bool
}

type referenceDataResponse struct {
	Datasets []refdata.Status `json:"datasets"`
	// Checking is true while an update check is under way.
	Checking bool `json:"checking"`
}

// WithReferenceData adds the reference data API:
//
//	GET  /api/reference-data         status of the AS, country, and IANA datasets
//	POST /api/reference-data/check   look for newer data now (admins)
//
// The status says whether each dataset is loaded, its version, and the
// outcome of the last update check. The UI uses it to tell users when a
// feature needs internet access. Any signed-in user can read it. Error
// messages are included for admins only, because they can reveal internal
// network details such as a proxy address.
//
// A check runs in the background, so the POST returns 202 Accepted at once;
// poll the status until checking is false.
func WithReferenceData(rd ReferenceData) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/reference-data", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, referenceDataStatus(r, rd))
		})
		rt.admin(http.MethodPost, "/api/reference-data/check", func(w http.ResponseWriter, r *http.Request) {
			rd.RequestCheck()
			writeJSON(w, http.StatusAccepted, referenceDataStatus(r, rd))
		})
	}
}

func referenceDataStatus(r *http.Request, rd ReferenceData) referenceDataResponse {
	datasets := slices.Clone(rd.Status())
	if user, ok := auth.UserFromContext(r.Context()); !ok || user.Role != auth.RoleAdmin {
		for i := range datasets {
			datasets[i].Message = ""
		}
	}
	return referenceDataResponse{Datasets: datasets, Checking: rd.Checking()}
}
