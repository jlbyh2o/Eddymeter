package api

import (
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/jlbyh2o/Eddymeter/internal/labels"
)

// WithSubnetLabels adds the subnet label API. Any signed-in user can list
// labels and look up an address; only admins can change labels.
//
//	GET    /api/subnet-labels                     list labels
//	POST   /api/subnet-labels                     create a label
//	GET    /api/subnet-labels/{id}                get a label
//	PATCH  /api/subnet-labels/{id}                rename, describe, or replace networks
//	DELETE /api/subnet-labels/{id}                delete a label
//	POST   /api/subnet-labels/{id}/cidrs          add one network
//	DELETE /api/subnet-labels/{id}/cidrs/{cidr}   remove one network
//	GET    /api/subnet-lookup?address=10.0.20.15  which labels cover an address
func WithSubnetLabels(logger *slog.Logger, svc *labels.Service) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/subnet-labels", handleListLabels(svc))
		rt.admin(http.MethodPost, "/api/subnet-labels", handleCreateLabel(logger, svc))
		rt.user(http.MethodGet, "/api/subnet-labels/{id}", handleGetLabel(svc))
		rt.admin(http.MethodPatch, "/api/subnet-labels/{id}", handleUpdateLabel(logger, svc))
		rt.admin(http.MethodDelete, "/api/subnet-labels/{id}", handleDeleteLabel(logger, svc))
		rt.admin(http.MethodPost, "/api/subnet-labels/{id}/cidrs", handleAddLabelCIDR(logger, svc))
		rt.admin(http.MethodDelete, "/api/subnet-labels/{id}/cidrs/{cidr...}", handleRemoveLabelCIDR(logger, svc))
		rt.user(http.MethodGet, "/api/subnet-lookup", handleSubnetLookup(svc))
	}
}

type labelsResponse struct {
	Labels []labels.Label `json:"labels"`
}

func handleListLabels(svc *labels.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, labelsResponse{Labels: svc.List()})
	}
}

// labelRequest is the body of create and update requests. In an update,
// omitted fields are left unchanged, and cidrs replaces every network.
type labelRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	// Internal defaults to true for a new label.
	Internal *bool    `json:"internal"`
	CIDRs    []string `json:"cidrs"`
}

func handleCreateLabel(logger *slog.Logger, svc *labels.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req labelRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		cidrs, err := labels.ParseCIDRs(req.CIDRs)
		if err != nil {
			writeLabelError(w, logger, err)
			return
		}
		nl := labels.NewLabel{CIDRs: cidrs, Internal: req.Internal}
		if req.Name != nil {
			nl.Name = *req.Name
		}
		if req.Description != nil {
			nl.Description = *req.Description
		}
		label, err := svc.Create(r.Context(), nl)
		if err != nil {
			writeLabelError(w, logger, err)
			return
		}
		recordAudit(r, "subnet_label.create", labelTarget(label), "Created subnet label %q with %s", label.Name, prefixList(label.CIDRs))
		writeJSON(w, http.StatusCreated, label)
	}
}

func handleGetLabel(svc *labels.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := labelID(w, r)
		if !ok {
			return
		}
		label, found := svc.Get(id)
		if !found {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: labels.ErrNotFound.Error()})
			return
		}
		writeJSON(w, http.StatusOK, label)
	}
}

func handleUpdateLabel(logger *slog.Logger, svc *labels.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := labelID(w, r)
		if !ok {
			return
		}
		var req labelRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		cidrs, err := labels.ParseCIDRs(req.CIDRs)
		if err != nil {
			writeLabelError(w, logger, err)
			return
		}
		label, err := svc.Update(r.Context(), id, labels.Update{
			Name:        req.Name,
			Description: req.Description,
			Internal:    req.Internal,
			CIDRs:       cidrs,
		})
		if err != nil {
			writeLabelError(w, logger, err)
			return
		}
		recordAudit(r, "subnet_label.update", labelTarget(label), "Updated subnet label %q, now with %s", label.Name, prefixList(label.CIDRs))
		writeJSON(w, http.StatusOK, label)
	}
}

func handleDeleteLabel(logger *slog.Logger, svc *labels.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := labelID(w, r)
		if !ok {
			return
		}
		old, _ := svc.Get(id)
		if err := svc.Delete(r.Context(), id); err != nil {
			writeLabelError(w, logger, err)
			return
		}
		recordAudit(r, "subnet_label.delete", auditTarget("subnet_label", id), "Deleted subnet label %q", old.Name)
		w.WriteHeader(http.StatusNoContent)
	}
}

type labelCIDRRequest struct {
	CIDR string `json:"cidr"`
}

func handleAddLabelCIDR(logger *slog.Logger, svc *labels.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := labelID(w, r)
		if !ok {
			return
		}
		var req labelCIDRRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		p, err := labels.ParseCIDR(req.CIDR)
		if err != nil {
			writeLabelError(w, logger, err)
			return
		}
		label, err := svc.AddCIDR(r.Context(), id, p)
		if err != nil {
			writeLabelError(w, logger, err)
			return
		}
		recordAudit(r, "subnet_label.add_network", labelTarget(label), "Added %s to subnet label %q", p, label.Name)
		writeJSON(w, http.StatusOK, label)
	}
}

func handleRemoveLabelCIDR(logger *slog.Logger, svc *labels.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := labelID(w, r)
		if !ok {
			return
		}
		p, err := labels.ParseCIDR(r.PathValue("cidr"))
		if err != nil {
			writeLabelError(w, logger, err)
			return
		}
		label, err := svc.RemoveCIDR(r.Context(), id, p)
		if err != nil {
			writeLabelError(w, logger, err)
			return
		}
		recordAudit(r, "subnet_label.remove_network", labelTarget(label), "Removed %s from subnet label %q", p, label.Name)
		writeJSON(w, http.StatusOK, label)
	}
}

type subnetLookupResponse struct {
	Address netip.Addr `json:"address"`
	// Matches lists every label network that contains the address, most
	// specific first. The first is the address's label; empty means the
	// address has none.
	Matches []labels.Match `json:"matches"`
}

func handleSubnetLookup(svc *labels.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		text := strings.TrimSpace(r.URL.Query().Get("address"))
		addr, err := netip.ParseAddr(text)
		if err != nil || addr.Zone() != "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "enter an IP address, such as 10.0.20.15 or 2001:db8::15"})
			return
		}
		addr = addr.Unmap()
		matches := svc.Snapshot().Matches(addr)
		if matches == nil {
			matches = []labels.Match{}
		}
		writeJSON(w, http.StatusOK, subnetLookupResponse{Address: addr, Matches: matches})
	}
}

// labelID parses the {id} path parameter, writing 404 if it is not a valid
// label ID.
func labelID(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil || id == 0 {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: labels.ErrNotFound.Error()})
		return 0, false
	}
	return uint32(id), true
}

// writeLabelError maps an error from the labels package to a JSON error
// response.
func writeLabelError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if validation, ok := errors.AsType[*labels.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: validation.Message})
		return
	}
	if conflict, ok := errors.AsType[*labels.ConflictError](err); ok {
		writeJSON(w, http.StatusConflict, errorResponse{Error: conflict.Message})
		return
	}
	if errors.Is(err, labels.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: err.Error()})
		return
	}
	writeError(w, logger, err)
}
