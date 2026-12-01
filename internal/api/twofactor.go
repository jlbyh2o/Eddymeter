package api

import (
	"log/slog"
	"net/http"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
)

// handleTwoFactorStatus reports the signed-in user's two-factor state and
// whether an admin requires two-factor for everyone.
func handleTwoFactorStatus(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, _ := auth.UserFromContext(r.Context())
		status, err := authn.TwoFactorStatus(r.Context(), user.ID)
		if err != nil {
			writeError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
	}
}

// handleBeginEnrollment generates a new TOTP key for the signed-in user to
// add to an authenticator app.
func handleBeginEnrollment(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, _ := auth.UserFromContext(r.Context())
		enrollment, err := authn.BeginEnrollment(r.Context(), user.ID)
		if err != nil {
			writeError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, enrollment)
	}
}

type enableRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

type recoveryCodesResponse struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

// handleConfirmEnrollment turns on two-factor once the user enters their
// password and a code from their app, and returns the recovery codes. The
// user's other sessions end.
func handleConfirmEnrollment(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req enableRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, _ := auth.UserFromContext(r.Context())
		sess, _ := auth.SessionFromContext(r.Context())
		codes, err := authn.ConfirmEnrollment(r.Context(), user.ID, req.Password, req.Code, sess.TokenHash)
		if err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "auth.two_factor_enable", auditTarget("user", user.ID), "Turned on two-factor authentication")
		writeJSON(w, http.StatusOK, recoveryCodesResponse{RecoveryCodes: codes})
	}
}

type passwordRequest struct {
	Password string `json:"password"`
}

// handleDisableTwoFactor turns off two-factor for the signed-in user after
// checking their password.
func handleDisableTwoFactor(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req passwordRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, _ := auth.UserFromContext(r.Context())
		if err := authn.DisableTwoFactor(r.Context(), user.ID, req.Password); err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "auth.two_factor_disable", auditTarget("user", user.ID), "Turned off two-factor authentication")
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleRegenerateRecoveryCodes replaces the signed-in user's recovery codes
// after checking their password.
func handleRegenerateRecoveryCodes(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req passwordRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, _ := auth.UserFromContext(r.Context())
		codes, err := authn.RegenerateRecoveryCodes(r.Context(), user.ID, req.Password)
		if err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "auth.recovery_codes", auditTarget("user", user.ID), "Replaced their two-factor recovery codes")
		writeJSON(w, http.StatusOK, recoveryCodesResponse{RecoveryCodes: codes})
	}
}

type twoFactorPolicy struct {
	Required *bool `json:"required"`
}

// handleSetTwoFactorPolicy turns the "require two-factor for all users"
// setting on or off.
func handleSetTwoFactorPolicy(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req twoFactorPolicy
		if !decodeJSON(w, r, &req) {
			return
		}
		if req.Required == nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: `"required" must be true or false`})
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		if err := authn.SetTwoFactorRequired(r.Context(), actor, *req.Required); err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "auth.two_factor_policy", noTarget, "%s", twoFactorPolicySummary(*req.Required))
		writeJSON(w, http.StatusOK, req)
	}
}

// handleResetTwoFactor turns off two-factor for another user, as an admin,
// and signs them out.
func handleResetTwoFactor(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		if err != nil {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "user not found"})
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		if err := authn.ResetTwoFactor(r.Context(), actor, id); err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "user.two_factor_reset", auditTarget("user", id), "Reset two-factor authentication for user %q", usernameFor(r, authn, id))
		w.WriteHeader(http.StatusNoContent)
	}
}
