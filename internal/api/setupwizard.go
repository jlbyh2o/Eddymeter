package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/wizard"
)

// WithSetupWizard adds the first-run setup wizard's API. The progress
// endpoints are for admins. The system check is public until the first
// admin account exists, because the wizard shows it before anyone can sign
// in; after that, it is for admins only.
//
//	GET  /api/setup/progress       the wizard state
//	PUT  /api/setup/progress       {"step": "device", "skipped": ["interfaces"]}
//	POST /api/setup/complete       marks setup as finished; returns the state
//	GET  /api/setup/system-check   database, memory, and disk checks
//
// The state is:
//
//	{"step": "device", "skipped": [], "completed": false, "completed_at": null}
func WithSetupWizard(logger *slog.Logger, svc *wizard.Service, checker *wizard.SystemChecker) Option {
	return func(rt *router) {
		rt.admin(http.MethodGet, "/api/setup/progress", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, wizardStateFor(svc.State()))
		})
		rt.admin(http.MethodPut, "/api/setup/progress", handleSetupProgress(logger, svc))
		rt.admin(http.MethodPost, "/api/setup/complete", func(w http.ResponseWriter, r *http.Request) {
			st, err := svc.Complete(r.Context())
			if err != nil {
				writeWizardError(w, logger, err)
				return
			}
			writeJSON(w, http.StatusOK, wizardStateFor(st))
		})

		check := func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, checker.Run(r.Context()))
		}
		adminCheck := rt.authn.RequireAdmin(http.HandlerFunc(check))
		rt.handle(http.MethodGet, "/api/setup/system-check", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			needed, err := rt.authn.SetupNeeded(r.Context())
			if err != nil {
				writeError(w, logger, err)
				return
			}
			if needed {
				check(w, r)
				return
			}
			adminCheck.ServeHTTP(w, r)
		}))
	}
}

type wizardStateJSON struct {
	Step        wizard.Step   `json:"step"`
	Skipped     []wizard.Step `json:"skipped"`
	Completed   bool          `json:"completed"`
	CompletedAt *time.Time    `json:"completed_at"`
}

func wizardStateFor(st wizard.State) wizardStateJSON {
	return wizardStateJSON{
		Step:        st.Step,
		Skipped:     st.Skipped,
		Completed:   st.Completed(),
		CompletedAt: st.CompletedAt,
	}
}

type setupProgressRequest struct {
	Step    wizard.Step   `json:"step"`
	Skipped []wizard.Step `json:"skipped"`
}

func handleSetupProgress(logger *slog.Logger, svc *wizard.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req setupProgressRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		st, err := svc.Progress(r.Context(), req.Step, req.Skipped)
		if err != nil {
			writeWizardError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, wizardStateFor(st))
	}
}

func writeWizardError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if v, ok := errors.AsType[*wizard.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: v.Message})
		return
	}
	logger.Error("setup wizard request failed", slog.Any("error", err))
	writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
}
