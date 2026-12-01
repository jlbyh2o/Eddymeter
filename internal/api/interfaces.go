package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
)

// WithInterfaces adds the interface API. Any signed-in user can list
// interfaces; naming them and setting their roles is for admins.
//
//	GET    /api/interfaces                                 every device's interfaces
//	GET    /api/devices/{id}/interfaces                    one device's interfaces
//	PATCH  /api/devices/{id}/interfaces/{ifindex}          name: {"name": "..."} ("" removes it)
//	PUT    /api/devices/{id}/interfaces/{ifindex}/role     set or confirm: {"role": "wan"|"lan"|"ignore"}
//	DELETE /api/devices/{id}/interfaces/{ifindex}/role     clear: back to the suggestion, if any
//	POST   /api/devices/{id}/accept-role-suggestions       confirm every suggested role
func WithInterfaces(logger *slog.Logger, svc *interfaces.Service, devs *devices.Service) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/interfaces", handleListAllInterfaces(svc))
		rt.user(http.MethodGet, "/api/devices/{id}/interfaces", handleListDeviceInterfaces(logger, svc, devs))
		rt.admin(http.MethodPatch, "/api/devices/{id}/interfaces/{ifindex}", handleRenameInterface(logger, svc))
		rt.admin(http.MethodPut, "/api/devices/{id}/interfaces/{ifindex}/role", handleSetInterfaceRole(logger, svc))
		rt.admin(http.MethodDelete, "/api/devices/{id}/interfaces/{ifindex}/role",
			handleInterfaceChange(logger, svc, "interface.role_clear", "Cleared the role of interface %s", svc.ClearRole))
		rt.admin(http.MethodPost, "/api/devices/{id}/accept-role-suggestions",
			handleAcceptRoleSuggestions(logger, svc, devs))
	}
}

type interfaceJSON struct {
	DeviceID uint32 `json:"device_id"`
	IfIndex  uint32 `json:"ifindex"`
	// Name is the name an admin gave the interface; DisplayName falls back
	// to its SNMP name.
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	// SNMPName (ifName), SNMPDescription (ifAlias), and SNMPSpeed (bits
	// per second) are read over SNMP; empty or 0 without SNMP.
	SNMPName        string `json:"snmp_name"`
	SNMPDescription string `json:"snmp_description"`
	SNMPSpeed       uint64 `json:"snmp_speed"`
	// Role and RoleSource are null when the interface is unassigned.
	Role       *interfaces.Role       `json:"role"`
	RoleSource *interfaces.RoleSource `json:"role_source"`
	Suggestion *suggestionJSON        `json:"suggestion"`
	Flows      uint64                 `json:"flows"`
	Bytes      uint64                 `json:"bytes"`
	// PublicShare is the share of IPv4 bytes to or from public addresses,
	// or null without IPv4 traffic. TrafficShare is the interface's share
	// of the bytes on all of the device's interfaces.
	PublicShare  *float64 `json:"public_share"`
	TrafficShare float64  `json:"traffic_share"`
	// FirstSeen and LastSeen are null for an interface found by SNMP that
	// hasn't carried flows.
	FirstSeen *time.Time `json:"first_seen"`
	LastSeen  *time.Time `json:"last_seen"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type suggestionJSON struct {
	Role   interfaces.Role `json:"role"`
	Reason string          `json:"reason"`
}

func interfaceResponse(in interfaces.Interface, deviceBytes uint64) interfaceJSON {
	out := interfaceJSON{
		DeviceID:        in.DeviceID,
		IfIndex:         in.IfIndex,
		Name:            in.Name,
		DisplayName:     in.DisplayName(),
		SNMPName:        in.SNMPName,
		SNMPDescription: in.SNMPDescription,
		SNMPSpeed:       in.SNMPSpeed,
		Flows:           in.Stats.Flows,
		Bytes:           in.Stats.Bytes,
		FirstSeen:       optionalTime(in.FirstSeen),
		LastSeen:        optionalTime(in.LastSeen),
		UpdatedAt:       in.UpdatedAt,
	}
	if in.Role != interfaces.RoleUnassigned {
		role, source := in.Role, in.RoleSource
		out.Role, out.RoleSource = &role, &source
	}
	if in.Suggestion.Role != interfaces.RoleUnassigned {
		out.Suggestion = &suggestionJSON{Role: in.Suggestion.Role, Reason: in.Suggestion.Reason}
	}
	if share, ok := in.Stats.PublicShare(); ok {
		out.PublicShare = &share
	}
	if deviceBytes > 0 {
		out.TrafficShare = float64(in.Stats.Bytes) / float64(deviceBytes)
	}
	return out
}

// interfacesResponse converts interfaces, computing each one's share of its
// device's traffic.
func interfacesResponse(list []interfaces.Interface) []interfaceJSON {
	totals := map[uint32]uint64{}
	for _, in := range list {
		totals[in.DeviceID] += in.Stats.Bytes
	}
	out := make([]interfaceJSON, len(list))
	for i, in := range list {
		out[i] = interfaceResponse(in, totals[in.DeviceID])
	}
	return out
}

// oneInterfaceResponse converts an interface after a change.
func oneInterfaceResponse(svc *interfaces.Service, in interfaces.Interface) interfaceJSON {
	var total uint64
	for _, other := range svc.ListDevice(in.DeviceID) {
		total += other.Stats.Bytes
	}
	return interfaceResponse(in, total)
}

type interfaceListResponse struct {
	Interfaces []interfaceJSON `json:"interfaces"`
}

func handleListAllInterfaces(svc *interfaces.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, interfaceListResponse{Interfaces: interfacesResponse(svc.List())})
	}
}

func handleListDeviceInterfaces(logger *slog.Logger, svc *interfaces.Service, devs *devices.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		if _, err := devs.Get(r.Context(), id); err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, interfaceListResponse{Interfaces: interfacesResponse(svc.ListDevice(id))})
	}
}

type interfaceNameRequest struct {
	Name string `json:"name"`
}

func handleRenameInterface(logger *slog.Logger, svc *interfaces.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := interfaceKey(w, r)
		if !ok {
			return
		}
		var req interfaceNameRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		in, err := svc.Rename(r.Context(), key, req.Name)
		if err != nil {
			writeInterfaceError(w, logger, err)
			return
		}
		recordAudit(r, "interface.rename", interfaceTarget(key), "Named interface %s %q", interfaceLabel(in), in.Name)
		writeJSON(w, http.StatusOK, oneInterfaceResponse(svc, in))
	}
}

type interfaceRoleRequest struct {
	Role interfaces.Role `json:"role"`
}

func handleSetInterfaceRole(logger *slog.Logger, svc *interfaces.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := interfaceKey(w, r)
		if !ok {
			return
		}
		var req interfaceRoleRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		in, err := svc.SetRole(r.Context(), key, req.Role)
		if err != nil {
			writeInterfaceError(w, logger, err)
			return
		}
		recordAudit(r, "interface.role", interfaceTarget(key), "Set the role of interface %s to %s", interfaceLabel(in), in.Role)
		writeJSON(w, http.StatusOK, oneInterfaceResponse(svc, in))
	}
}

// handleInterfaceChange handles a change that takes no input. auditFormat
// describes it, given the interface.
func handleInterfaceChange(logger *slog.Logger, svc *interfaces.Service, auditAction, auditFormat string,
	change func(ctx context.Context, key interfaces.Key) (interfaces.Interface, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := interfaceKey(w, r)
		if !ok {
			return
		}
		in, err := change(r.Context(), key)
		if err != nil {
			writeInterfaceError(w, logger, err)
			return
		}
		recordAudit(r, auditAction, interfaceTarget(key), auditFormat, interfaceLabel(in))
		writeJSON(w, http.StatusOK, oneInterfaceResponse(svc, in))
	}
}

type acceptSuggestionsResponse struct {
	Accepted   int             `json:"accepted"`
	Interfaces []interfaceJSON `json:"interfaces"`
}

func handleAcceptRoleSuggestions(logger *slog.Logger, svc *interfaces.Service, devs *devices.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		if _, err := devs.Get(r.Context(), id); err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		n, err := svc.AcceptSuggestions(r.Context(), id)
		if err != nil {
			writeInterfaceError(w, logger, err)
			return
		}
		recordAudit(r, "interface.accept_suggestions", auditTarget("device", id), "Accepted %d suggested interface roles", n)
		writeJSON(w, http.StatusOK, acceptSuggestionsResponse{
			Accepted:   n,
			Interfaces: interfacesResponse(svc.ListDevice(id)),
		})
	}
}

// interfaceKey parses the {id} and {ifindex} path parameters. It writes a
// 404 response and returns false if they are not valid.
func interfaceKey(w http.ResponseWriter, r *http.Request) (interfaces.Key, bool) {
	id, ok := deviceID(w, r)
	if !ok {
		return interfaces.Key{}, false
	}
	ifIndex, err := strconv.ParseUint(r.PathValue("ifindex"), 10, 32)
	if err != nil || ifIndex == 0 {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: interfaces.ErrNotFound.Error()})
		return interfaces.Key{}, false
	}
	return interfaces.Key{DeviceID: id, IfIndex: uint32(ifIndex)}, true
}

// writeInterfaceError maps an error from the interfaces package to a JSON
// error response. Unexpected errors are logged and reported without
// details.
func writeInterfaceError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if validation, ok := errors.AsType[*interfaces.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: validation.Message})
		return
	}
	switch {
	case errors.Is(err, interfaces.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: err.Error()})
	case errors.Is(err, interfaces.ErrNameTaken):
		writeJSON(w, http.StatusConflict, errorResponse{Error: err.Error()})
	default:
		logger.Error("request failed", slog.Any("error", err))
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
	}
}
