package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/savedviews"
)

// WithSavedViews adds the saved Explore view API. Every signed-in user can
// list views, save their own, and share them; see package savedviews for
// who may change which view.
//
//	GET    /api/saved-views       the user's own views and every shared view
//	POST   /api/saved-views       save a view
//	GET    /api/saved-views/{id}  get a view
//	PATCH  /api/saved-views/{id}  rename, save over, share, or unshare
//	DELETE /api/saved-views/{id}  delete a view
func WithSavedViews(logger *slog.Logger, svc *savedviews.Service) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/saved-views", handleListViews(logger, svc, rt.authn))
		rt.user(http.MethodPost, "/api/saved-views", handleCreateView(logger, svc, rt.authn))
		rt.user(http.MethodGet, "/api/saved-views/{id}", handleGetView(logger, svc, rt.authn))
		rt.user(http.MethodPatch, "/api/saved-views/{id}", handleUpdateView(logger, svc, rt.authn))
		rt.user(http.MethodDelete, "/api/saved-views/{id}", handleDeleteView(logger, svc))
	}
}

// savedViewJSON is a view as the API returns it, with what the requesting
// user may do with it.
type savedViewJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// OwnerID is null for a shared view whose owner's account was deleted.
	OwnerID *int64 `json:"owner_id"`
	// OwnerName is the owner's display name, or username if they have none;
	// empty without an owner.
	OwnerName string          `json:"owner_name"`
	Shared    bool            `json:"shared"`
	State     json.RawMessage `json:"state"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	// Mine is true for the requesting user's own views.
	Mine bool `json:"mine"`
	// CanEdit is true if the requesting user may change or delete the view.
	CanEdit bool `json:"can_edit"`
}

type savedViewsResponse struct {
	Views []savedViewJSON `json:"views"`
}

// savedViewRequest is the body of create and update requests. In an
// update, omitted fields are left unchanged.
type savedViewRequest struct {
	Name   *string         `json:"name"`
	Shared *bool           `json:"shared"`
	State  json.RawMessage `json:"state"`
}

func viewActor(r *http.Request) savedviews.Actor {
	user, _ := auth.UserFromContext(r.Context())
	return savedviews.Actor{UserID: user.ID, Admin: user.IsAdmin()}
}

// viewResponses converts views for the requesting user, looking up their
// owners' names.
func viewResponses(r *http.Request, authn *auth.Service, a savedviews.Actor, views []savedviews.View) ([]savedViewJSON, error) {
	names := map[int64]string{}
	for _, v := range views {
		if v.OwnerID != nil && !v.OwnedBy(a.UserID) {
			users, err := authn.ListUsers(r.Context())
			if err != nil {
				return nil, err
			}
			for _, u := range users {
				names[u.ID] = userName(u)
			}
			break
		}
	}
	if me, ok := auth.UserFromContext(r.Context()); ok {
		names[me.ID] = userName(me)
	}
	out := make([]savedViewJSON, len(views))
	for i, v := range views {
		out[i] = savedViewJSON{
			ID:        v.ID,
			Name:      v.Name,
			OwnerID:   v.OwnerID,
			Shared:    v.Shared,
			State:     v.State,
			CreatedAt: v.CreatedAt,
			UpdatedAt: v.UpdatedAt,
			Mine:      v.OwnedBy(a.UserID),
			CanEdit:   v.EditableBy(a),
		}
		if v.OwnerID != nil {
			out[i].OwnerName = names[*v.OwnerID]
		}
	}
	return out, nil
}

func userName(u auth.User) string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.Username
}

func writeViews(w http.ResponseWriter, r *http.Request, logger *slog.Logger, authn *auth.Service, status int, a savedviews.Actor, v savedviews.View) {
	out, err := viewResponses(r, authn, a, []savedviews.View{v})
	if err != nil {
		writeViewError(w, logger, err)
		return
	}
	writeJSON(w, status, out[0])
}

func handleListViews(logger *slog.Logger, svc *savedviews.Service, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := viewActor(r)
		views, err := svc.List(r.Context(), a)
		if err != nil {
			writeViewError(w, logger, err)
			return
		}
		out, err := viewResponses(r, authn, a, views)
		if err != nil {
			writeViewError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, savedViewsResponse{Views: out})
	}
}

func handleCreateView(logger *slog.Logger, svc *savedviews.Service, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req savedViewRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		a := viewActor(r)
		name := ""
		if req.Name != nil {
			name = *req.Name
		}
		v, err := svc.Create(r.Context(), a, name, req.Shared != nil && *req.Shared, req.State)
		if err != nil {
			writeViewError(w, logger, err)
			return
		}
		recordViewChange(r, "saved_view.create", v, "Saved shared view %q")
		writeViews(w, r, logger, authn, http.StatusCreated, a, v)
	}
}

func handleGetView(logger *slog.Logger, svc *savedviews.Service, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := viewID(w, r)
		if !ok {
			return
		}
		a := viewActor(r)
		v, err := svc.Get(r.Context(), a, id)
		if err != nil {
			writeViewError(w, logger, err)
			return
		}
		writeViews(w, r, logger, authn, http.StatusOK, a, v)
	}
}

func handleUpdateView(logger *slog.Logger, svc *savedviews.Service, authn *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := viewID(w, r)
		if !ok {
			return
		}
		var req savedViewRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		a := viewActor(r)
		old, _ := svc.Get(r.Context(), a, id)
		v, err := svc.Update(r.Context(), a, id, savedviews.Update{Name: req.Name, Shared: req.Shared, State: req.State})
		if err != nil {
			writeViewError(w, logger, err)
			return
		}
		recordViewUpdate(r, old, v)
		writeViews(w, r, logger, authn, http.StatusOK, a, v)
	}
}

func handleDeleteView(logger *slog.Logger, svc *savedviews.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := viewID(w, r)
		if !ok {
			return
		}
		old, _ := svc.Get(r.Context(), viewActor(r), id)
		if err := svc.Delete(r.Context(), viewActor(r), id); err != nil {
			writeViewError(w, logger, err)
			return
		}
		recordViewChange(r, "saved_view.delete", old, "Deleted shared view %q")
		w.WriteHeader(http.StatusNoContent)
	}
}

// viewID parses the {id} path parameter, writing 404 if it is not a valid
// view ID.
func viewID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: savedviews.ErrNotFound.Error()})
		return 0, false
	}
	return id, true
}

// writeViewError maps an error from the savedviews package to a JSON error
// response.
func writeViewError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if validation, ok := errors.AsType[*savedviews.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: validation.Message})
		return
	}
	if conflict, ok := errors.AsType[*savedviews.ConflictError](err); ok {
		writeJSON(w, http.StatusConflict, errorResponse{Error: conflict.Message})
		return
	}
	switch {
	case errors.Is(err, savedviews.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: err.Error()})
	case errors.Is(err, savedviews.ErrForbidden):
		writeJSON(w, http.StatusForbidden, errorResponse{Error: err.Error()})
	default:
		writeError(w, logger, err)
	}
}
