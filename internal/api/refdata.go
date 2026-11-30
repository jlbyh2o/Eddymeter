package api

import (
	"net/http"
	"slices"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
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
//
// Error messages are included for admins only, because they can reveal
// internal network details such as a proxy address.
func WithReferenceData(rd ReferenceData) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/reference-data", func(w http.ResponseWriter, r *http.Request) {
			datasets := slices.Clone(rd.Status())
			if user, ok := auth.UserFromContext(r.Context()); !ok || user.Role != auth.RoleAdmin {
				for i := range datasets {
					datasets[i].Message = ""
				}
			}
			writeJSON(w, http.StatusOK, referenceDataResponse{Datasets: datasets})
		})
	}
}
