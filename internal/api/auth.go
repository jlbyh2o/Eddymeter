package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"github.com/jlbyh2o/Flowalyzer/internal/audit"
	"github.com/jlbyh2o/Flowalyzer/internal/auth"
)

// maxBodyBytes limits JSON request bodies.
const maxBodyBytes = 64 << 10

func registerAuthRoutes(rt *router, logger *slog.Logger, authn *auth.Service) {
	rt.public(http.MethodGet, "/api/setup/status", handleSetupStatus(logger, authn))
	rt.public(http.MethodPost, "/api/setup/admin", handleSetupAdmin(logger, authn))
	rt.public(http.MethodPost, "/api/auth/login", handleLogin(logger, authn))
	rt.public(http.MethodPost, "/api/auth/login/two-factor", handleLoginTwoFactor(logger, authn))
	rt.public(http.MethodPost, "/api/auth/logout", handleLogout(logger, authn))
	// Users who must turn on two-factor before anything else can still
	// reach these.
	rt.session(http.MethodGet, "/api/auth/me", handleMe(logger, authn))
	rt.session(http.MethodGet, "/api/auth/two-factor", handleTwoFactorStatus(logger, authn))
	rt.session(http.MethodPost, "/api/auth/two-factor/setup", handleBeginEnrollment(logger, authn))
	rt.session(http.MethodPost, "/api/auth/two-factor/enable", handleConfirmEnrollment(logger, authn))

	rt.user(http.MethodPost, "/api/auth/password", handleChangePassword(logger, authn))
	rt.user(http.MethodPost, "/api/auth/two-factor/disable", handleDisableTwoFactor(logger, authn))
	rt.user(http.MethodPost, "/api/auth/two-factor/recovery-codes", handleRegenerateRecoveryCodes(logger, authn))
	rt.admin(http.MethodPut, "/api/auth/two-factor/policy", handleSetTwoFactorPolicy(logger, authn))
}

type setupStatusResponse struct {
	// NeedsSetup is true until the first admin account exists.
	NeedsSetup bool `json:"needs_setup"`
}

func handleSetupStatus(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		needed, err := authn.SetupNeeded(r.Context())
		if err != nil {
			writeError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, setupStatusResponse{NeedsSetup: needed})
	}
}

type newUserRequest struct {
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Password    string    `json:"password"`
	Role        auth.Role `json:"role"`
}

// handleSetupAdmin creates the first admin account and signs it in. It only
// works while no accounts exist.
func handleSetupAdmin(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req newUserRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, token, err := authn.CreateFirstAdmin(r.Context(), auth.NewUser{
			Username:    req.Username,
			DisplayName: req.DisplayName,
			Password:    req.Password,
		})
		if err != nil {
			writeError(w, logger, err)
			return
		}
		recordAuditAs(r, auditActor(user), "user.create", auditTarget("user", user.ID), "Created the first admin account, %q", user.Username)
		auth.SetSessionCookie(w, token, authn.SessionExpiry())
		writeMe(w, r, logger, authn, http.StatusCreated, user)
	}
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func handleLogin(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req loginRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, token, err := authn.Login(r.Context(), req.Username, req.Password, r.RemoteAddr)
		if challenge, ok := errors.AsType[*auth.TwoFactorRequiredError](err); ok {
			auth.SetChallengeCookie(w, challenge.Challenge, challenge.ExpiresAt)
			writeJSON(w, http.StatusOK, twoFactorRequiredResponse{TwoFactorRequired: true})
			return
		}
		if errors.Is(err, auth.ErrInvalidCredentials) {
			recordFailedSignIn(r, authn, req.Username)
		}
		if err != nil {
			writeError(w, logger, err)
			return
		}
		recordAuditAs(r, auditActor(user), "auth.login", auditTarget("user", user.ID), "Signed in")
		startSession(w, r, logger, authn, token)
		writeMe(w, r, logger, authn, http.StatusOK, user)
	}
}

// twoFactorRequiredResponse answers a correct password for an account that
// uses two-factor. The browser then posts a code to
// /api/auth/login/two-factor.
type twoFactorRequiredResponse struct {
	TwoFactorRequired bool `json:"two_factor_required"`
}

// startSession sets the session cookie, replacing and ending any session
// the browser already had.
func startSession(w http.ResponseWriter, r *http.Request, logger *slog.Logger, authn *auth.Service, token string) {
	if old := auth.SessionToken(r); old != "" {
		if err := authn.Logout(r.Context(), old); err != nil {
			logger.Warn("end previous session", slog.Any("error", err))
		}
	}
	auth.SetSessionCookie(w, token, authn.SessionExpiry())
}

type secondFactorRequest struct {
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

// handleLoginTwoFactor finishes a sign-in with a TOTP or recovery code.
func handleLoginTwoFactor(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req secondFactorRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, token, err := authn.LoginTwoFactor(r.Context(), auth.ChallengeToken(r),
			auth.SecondFactor{Code: req.Code, RecoveryCode: req.RecoveryCode}, r.RemoteAddr)
		if errors.Is(err, auth.ErrChallengeExpired) {
			auth.ClearChallengeCookie(w)
		}
		if errors.Is(err, auth.ErrInvalidCode) {
			recordAuditAs(r, audit.Actor{Name: user.Username}, "auth.login_failed", auditTarget("user", user.ID), "Sign-in failed: wrong two-factor code")
		}
		if err != nil {
			writeError(w, logger, err)
			return
		}
		auth.ClearChallengeCookie(w)
		recordAuditAs(r, auditActor(user), "auth.login", auditTarget("user", user.ID), "Signed in with two-factor")
		startSession(w, r, logger, authn, token)
		writeMe(w, r, logger, authn, http.StatusOK, user)
	}
}

func handleLogout(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Clear the cookie even if the session cannot be deleted, so the
		// browser is signed out either way.
		auth.ClearSessionCookie(w)
		if err := authn.Logout(r.Context(), auth.SessionToken(r)); err != nil {
			writeError(w, logger, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type meResponse struct {
	auth.User
	// TwoFactorEnrollmentRequired is true when the user must turn on
	// two-factor before using anything else.
	TwoFactorEnrollmentRequired bool `json:"two_factor_enrollment_required"`
}

func handleMe(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, _ := auth.UserFromContext(r.Context())
		writeMe(w, r, logger, authn, http.StatusOK, user)
	}
}

// writeMe answers with the signed-in user, as /api/auth/me does. Sign-in
// endpoints use it too, so the UI learns at once whether the user must set
// up two-factor.
func writeMe(w http.ResponseWriter, r *http.Request, logger *slog.Logger, authn *auth.Service, status int, user auth.User) {
	mustEnroll, err := authn.EnrollmentRequired(r.Context(), user)
	if err != nil {
		writeError(w, logger, err)
		return
	}
	writeJSON(w, status, meResponse{User: user, TwoFactorEnrollmentRequired: mustEnroll})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// handleChangePassword changes the signed-in user's password and ends their
// other sessions.
func handleChangePassword(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req changePasswordRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, _ := auth.UserFromContext(r.Context())
		sess, _ := auth.SessionFromContext(r.Context())
		if err := authn.ChangePassword(r.Context(), user.ID, req.CurrentPassword, req.NewPassword, sess.TokenHash); err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "auth.password_change", auditTarget("user", user.ID), "Changed their own password")
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeJSON reads a JSON request body into v. It writes an error response
// and returns false if the body is not JSON or cannot be decoded.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONLimit(w, r, v, maxBodyBytes)
}

// decodeJSONLimit is decodeJSON for a body of up to limit bytes.
func decodeJSONLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, errorResponse{Error: "request body must be application/json"})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid JSON request body"})
		return false
	}
	return true
}

// writeError maps an error from the auth package to a JSON error response.
// Unexpected errors are logged and reported without details.
func writeError(w http.ResponseWriter, logger *slog.Logger, err error) {
	var status int
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrNoSession):
		status = http.StatusUnauthorized
	case errors.Is(err, auth.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, auth.ErrSetupComplete), errors.Is(err, auth.ErrUsernameTaken),
		errors.Is(err, auth.ErrLastAdmin), errors.Is(err, auth.ErrDeleteSelf):
		status = http.StatusConflict
	case errors.Is(err, auth.ErrWrongPassword), errors.Is(err, auth.ErrInvalidCode):
		// Not 401: the session (or sign-in) is still valid, and the UI
		// treats 401 as signed out.
		status = http.StatusBadRequest
	case errors.Is(err, auth.ErrChallengeExpired):
		status = http.StatusUnauthorized
	case errors.Is(err, auth.ErrTwoFactorEnabled), errors.Is(err, auth.ErrTwoFactorNotEnabled),
		errors.Is(err, auth.ErrNoEnrollment), errors.Is(err, auth.ErrTwoFactorRequired),
		errors.Is(err, auth.ErrEnrollFirst), errors.Is(err, auth.ErrResetSelf):
		status = http.StatusConflict
	case errors.Is(err, auth.ErrTwoFactorUnavailable):
		status = http.StatusServiceUnavailable
	}
	if validation, ok := errors.AsType[*auth.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: validation.Message})
		return
	}
	if limited, ok := errors.AsType[*auth.RateLimitError](err); ok {
		w.Header().Set("Retry-After", strconv.Itoa(limited.Seconds()))
		writeJSON(w, http.StatusTooManyRequests, errorResponse{Error: limited.Error()})
		return
	}
	if status != 0 {
		writeJSON(w, status, errorResponse{Error: err.Error()})
		return
	}
	logger.Error("request failed", slog.Any("error", err))
	writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
}

// pathID parses a numeric path parameter.
func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return id, nil
}
