package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
)

// maxBodyBytes limits JSON request bodies.
const maxBodyBytes = 64 << 10

func registerAuthRoutes(rt *router, logger *slog.Logger, authn *auth.Service) {
	rt.public(http.MethodGet, "/api/setup/status", handleSetupStatus(logger, authn))
	rt.public(http.MethodPost, "/api/setup/admin", handleSetupAdmin(logger, authn))
	rt.public(http.MethodPost, "/api/auth/login", handleLogin(logger, authn))
	rt.public(http.MethodPost, "/api/auth/logout", handleLogout(logger, authn))
	rt.user(http.MethodGet, "/api/auth/me", handleMe)
	rt.user(http.MethodPost, "/api/auth/password", handleChangePassword(logger, authn))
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
		auth.SetSessionCookie(w, token, authn.SessionExpiry())
		writeJSON(w, http.StatusCreated, user)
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
		if err != nil {
			writeError(w, logger, err)
			return
		}
		// Replace any session the browser already had.
		if old := auth.SessionToken(r); old != "" {
			if err := authn.Logout(r.Context(), old); err != nil {
				logger.Warn("end previous session", slog.Any("error", err))
			}
		}
		auth.SetSessionCookie(w, token, authn.SessionExpiry())
		writeJSON(w, http.StatusOK, user)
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

func handleMe(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFromContext(r.Context())
	writeJSON(w, http.StatusOK, user)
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
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeJSON reads a JSON request body into v. It writes an error response
// and returns false if the body is not JSON or cannot be decoded.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, errorResponse{Error: "request body must be application/json"})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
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
	case errors.Is(err, auth.ErrWrongPassword):
		// Not 401: the session is valid, and the UI treats 401 as signed out.
		status = http.StatusBadRequest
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
