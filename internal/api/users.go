package api

import (
	"log/slog"
	"net/http"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
)

// registerUserRoutes adds the admin-only user management API.
func registerUserRoutes(rt *router, logger *slog.Logger, authn *auth.Service) {
	rt.admin(http.MethodGet, "/api/users", handleListUsers(logger, authn))
	rt.admin(http.MethodPost, "/api/users", handleCreateUser(logger, authn))
	rt.admin(http.MethodPatch, "/api/users/{id}", handleUpdateUser(logger, authn))
	rt.admin(http.MethodDelete, "/api/users/{id}", handleDeleteUser(logger, authn))
	rt.admin(http.MethodPost, "/api/users/{id}/password", handleResetPassword(logger, authn))
	rt.admin(http.MethodDelete, "/api/users/{id}/two-factor", handleResetTwoFactor(logger, authn))
}

type usersResponse struct {
	Users []auth.User `json:"users"`
}

func handleListUsers(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		users, err := authn.ListUsers(r.Context())
		if err != nil {
			writeError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, usersResponse{Users: users})
	}
}

func handleCreateUser(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req newUserRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, err := authn.CreateUser(r.Context(), auth.NewUser{
			Username:    req.Username,
			DisplayName: req.DisplayName,
			Password:    req.Password,
			Role:        req.Role,
		})
		if err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "user.create", auditTarget("user", user.ID), "Created user %q with the %s role", user.Username, user.Role)
		writeJSON(w, http.StatusCreated, user)
	}
}

type updateUserRequest struct {
	DisplayName *string    `json:"display_name"`
	Role        *auth.Role `json:"role"`
}

func handleUpdateUser(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		if err != nil {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "user not found"})
			return
		}
		var req updateUserRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		user, err := authn.UpdateUser(r.Context(), id, auth.UserUpdate{DisplayName: req.DisplayName, Role: req.Role})
		if err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "user.update", auditTarget("user", id), "Updated user %q: %s", user.Username, userUpdateSummary(user, req))
		writeJSON(w, http.StatusOK, user)
	}
}

func handleDeleteUser(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		if err != nil {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "user not found"})
			return
		}
		actor, _ := auth.UserFromContext(r.Context())
		name := usernameFor(r, authn, id)
		if err := authn.DeleteUser(r.Context(), actor.ID, id); err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "user.delete", auditTarget("user", id), "Deleted user %q", name)
		w.WriteHeader(http.StatusNoContent)
	}
}

type resetPasswordRequest struct {
	Password string `json:"password"`
}

// handleResetPassword sets another user's password and ends that user's
// sessions. If admins reset their own password this way, their current
// session is kept.
func handleResetPassword(logger *slog.Logger, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		if err != nil {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "user not found"})
			return
		}
		var req resetPasswordRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		sess, _ := auth.SessionFromContext(r.Context())
		if err := authn.ResetPassword(r.Context(), id, req.Password, sess.TokenHash); err != nil {
			writeError(w, logger, err)
			return
		}
		recordAudit(r, "user.password_reset", auditTarget("user", id), "Reset the password of user %q", usernameFor(r, authn, id))
		w.WriteHeader(http.StatusNoContent)
	}
}
