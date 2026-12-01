package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/health"
)

// DeviceHealth reports device health. *health.Service implements it.
type DeviceHealth interface {
	Summaries(ctx context.Context) (map[uint32]health.Summary, error)
	Report(ctx context.Context, id uint32) (health.Report, error)
}

var _ PrefixDismissals = (*health.Service)(nil)

// PrefixDismissals dismisses and restores the prefixes a device's health
// suggests adding as internal networks. *health.Service implements it; a
// DeviceHealth that doesn't gets no routes for it.
type PrefixDismissals interface {
	DismissPrefix(ctx context.Context, id uint32, p netip.Prefix) (netip.Prefix, error)
	RestorePrefix(ctx context.Context, id uint32, p netip.Prefix) (netip.Prefix, error)
}

// WithDevices adds the device API. Any signed-in user can list devices and
// see their health; approving, renaming, ignoring, and deleting them is for
// admins. With a nil DeviceHealth, devices are listed without a health
// summary and the health route is not added.
//
//	GET    /api/devices                 list devices with their activity and health summary
//	GET    /api/devices/{id}            one device
//	GET    /api/devices/{id}/health     one device's health report
//	POST   /api/devices/{id}/dismissed-prefixes            stop suggesting a prefix as internal: {"prefix": "2001:db8:1:2::/64"}
//	DELETE /api/devices/{id}/dismissed-prefixes/{prefix}   suggest it again
//	PATCH  /api/devices/{id}            rename: {"name": "..."}
//	DELETE /api/devices/{id}            delete
//	POST   /api/devices/{id}/approve    approve and name: {"name": "..."}
//	POST   /api/devices/{id}/ignore     ignore (discard its flows)
//	POST   /api/devices/{id}/unignore   move an ignored device back to pending
//	PUT    /api/devices/{id}/vendor     set the vendor hint: {"vendor_hint": "MikroTik"}
//	PUT    /api/devices/{id}/direction  set where direction comes from: {"direction_from": "addresses"}
func WithDevices(logger *slog.Logger, svc *devices.Service, deviceHealth DeviceHealth) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/devices", handleListDevices(logger, svc, deviceHealth))
		rt.user(http.MethodGet, "/api/devices/{id}", handleGetDevice(logger, svc))
		if deviceHealth != nil {
			rt.user(http.MethodGet, "/api/devices/{id}/health", handleDeviceHealth(logger, deviceHealth))
			if d, ok := deviceHealth.(PrefixDismissals); ok {
				rt.admin(http.MethodPost, "/api/devices/{id}/dismissed-prefixes", handleDismissPrefix(logger, svc, d))
				rt.admin(http.MethodDelete, "/api/devices/{id}/dismissed-prefixes/{prefix...}", handleRestorePrefix(logger, svc, d))
			}
		}
		rt.admin(http.MethodPatch, "/api/devices/{id}", handleNamedDeviceAction(logger, "device.rename", "Renamed device %s to %q", svc.Rename))
		rt.admin(http.MethodDelete, "/api/devices/{id}", handleDeleteDevice(logger, svc))
		rt.admin(http.MethodPost, "/api/devices/{id}/approve", handleNamedDeviceAction(logger, "device.approve", "Approved device %s as %q", svc.Approve))
		rt.admin(http.MethodPost, "/api/devices/{id}/ignore", handleDeviceAction(logger, "device.ignore", "Ignored device %s (%q)", svc.Ignore))
		rt.admin(http.MethodPost, "/api/devices/{id}/unignore", handleDeviceAction(logger, "device.unignore", "Moved ignored device %s (%q) back to pending", svc.Unignore))
		rt.admin(http.MethodPut, "/api/devices/{id}/vendor", handleSetVendorHint(logger, svc))
		rt.admin(http.MethodPut, "/api/devices/{id}/direction", handleSetDirectionFrom(logger, svc))
	}
}

type deviceJSON struct {
	ID         uint32         `json:"id"`
	Address    string         `json:"address"`
	Name       string         `json:"name"`
	Status     devices.Status `json:"status"`
	VendorHint string         `json:"vendor_hint"`
	// DirectionFrom is "interfaces" or "addresses".
	DirectionFrom devices.DirectionFrom `json:"direction_from"`
	Protocol      string                `json:"protocol"`
	FirstSeen     time.Time             `json:"first_seen"`
	LastSeen      time.Time             `json:"last_seen"`
	PacketRate    float64               `json:"packet_rate"`
	FlowRate      float64               `json:"flow_rate"`
	Live          *deviceLiveJSON       `json:"live"`
	CreatedAt     time.Time             `json:"created_at"`
	UpdatedAt     time.Time             `json:"updated_at"`
	// Health is set in device lists, for approved devices.
	Health *healthSummaryJSON `json:"health,omitempty"`
}

// deviceLiveJSON holds the collector's counters for a device, counted since
// the collector started tracking it.
type deviceLiveJSON struct {
	Since             time.Time  `json:"since"`
	Packets           uint64     `json:"packets"`
	Bytes             uint64     `json:"bytes"`
	Flows             uint64     `json:"flows"`
	DecodeErrors      uint64     `json:"decode_errors"`
	Unsupported       uint64     `json:"unsupported"`
	TemplateMisses    uint64     `json:"template_misses"`
	DroppedSets       uint64     `json:"dropped_sets"`
	RejectedTemplates uint64     `json:"rejected_templates"`
	QueueDrops        uint64     `json:"queue_drops"`
	LastError         string     `json:"last_error"`
	LastErrorAt       *time.Time `json:"last_error_at"`
}

func deviceResponse(v devices.View) deviceJSON {
	out := deviceJSON{
		ID:            v.ID,
		Address:       v.Addr.String(),
		Name:          v.Name,
		Status:        v.Status,
		VendorHint:    v.VendorHint,
		DirectionFrom: v.DirectionFrom,
		Protocol:      v.Protocol,
		FirstSeen:     v.FirstSeen,
		LastSeen:      v.LastSeen,
		PacketRate:    v.PacketRate,
		FlowRate:      v.FlowRate,
		CreatedAt:     v.CreatedAt,
		UpdatedAt:     v.UpdatedAt,
	}
	if l := v.Live; l != nil {
		out.Live = &deviceLiveJSON{
			Since:             l.Since,
			Packets:           l.Packets,
			Bytes:             l.Bytes,
			Flows:             l.Flows,
			DecodeErrors:      l.DecodeErrors,
			Unsupported:       l.Unsupported,
			TemplateMisses:    l.TemplateMisses,
			DroppedSets:       l.DroppedSets,
			RejectedTemplates: l.RejectedTemplates,
			QueueDrops:        l.QueueDrops,
			LastError:         l.LastError,
			LastErrorAt:       optionalTime(l.LastErrorAt),
		}
	}
	return out
}

type devicesResponse struct {
	Devices []deviceJSON `json:"devices"`
}

func handleListDevices(logger *slog.Logger, svc *devices.Service, deviceHealth DeviceHealth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		views, err := svc.List(r.Context())
		if err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		var summaries map[uint32]health.Summary
		if deviceHealth != nil {
			// The list is still useful without health summaries.
			if summaries, err = deviceHealth.Summaries(r.Context()); err != nil {
				logger.Error("could not summarize device health", slog.Any("error", err))
			}
		}
		resp := devicesResponse{Devices: make([]deviceJSON, len(views))}
		for i, v := range views {
			resp.Devices[i] = deviceResponse(v)
			if sum, ok := summaries[v.ID]; ok {
				resp.Devices[i].Health = healthSummaryResponse(sum)
			}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func handleGetDevice(logger *slog.Logger, svc *devices.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		v, err := svc.Get(r.Context(), id)
		if err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, deviceResponse(v))
	}
}

type deviceNameRequest struct {
	Name string `json:"name"`
}

// handleNamedDeviceAction handles approve and rename, which take a name.
// auditFormat describes the change, given the device's address and name.
func handleNamedDeviceAction(logger *slog.Logger, auditAction, auditFormat string,
	action func(ctx context.Context, id uint32, name string) (devices.View, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		var req deviceNameRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		v, err := action(r.Context(), id, req.Name)
		if err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		recordAudit(r, auditAction, auditTarget("device", id), auditFormat, v.Addr, v.Name)
		writeJSON(w, http.StatusOK, deviceResponse(v))
	}
}

// handleDeviceAction handles ignore and unignore. auditFormat describes the
// change, given the device's address and name.
func handleDeviceAction(logger *slog.Logger, auditAction, auditFormat string,
	action func(ctx context.Context, id uint32) (devices.View, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		v, err := action(r.Context(), id)
		if err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		recordAudit(r, auditAction, auditTarget("device", id), auditFormat, v.Addr, v.Name)
		writeJSON(w, http.StatusOK, deviceResponse(v))
	}
}

type deviceVendorRequest struct {
	VendorHint string `json:"vendor_hint"`
}

func handleSetVendorHint(logger *slog.Logger, svc *devices.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		var req deviceVendorRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		v, err := svc.SetVendorHint(r.Context(), id, req.VendorHint)
		if err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		recordAudit(r, "device.vendor", auditTarget("device", id), "Set the vendor of device %s (%q) to %q", v.Addr, v.Name, v.VendorHint)
		writeJSON(w, http.StatusOK, deviceResponse(v))
	}
}

type deviceDirectionRequest struct {
	DirectionFrom string `json:"direction_from"`
}

func handleSetDirectionFrom(logger *slog.Logger, svc *devices.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		var req deviceDirectionRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		dir, err := devices.ParseDirectionFrom(req.DirectionFrom)
		if err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		v, err := svc.SetDirectionFrom(r.Context(), id, dir)
		if err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		recordAudit(r, "device.direction", auditTarget("device", id), "Set device %s (%q) to derive direction from %s", v.Addr, v.Name, v.DirectionFrom)
		writeJSON(w, http.StatusOK, deviceResponse(v))
	}
}

func handleDeleteDevice(logger *slog.Logger, svc *devices.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		old, _ := svc.Get(r.Context(), id)
		if err := svc.Delete(r.Context(), id); err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		recordAudit(r, "device.delete", auditTarget("device", id), "Deleted device %s", deviceLabel(old))
		w.WriteHeader(http.StatusNoContent)
	}
}

// deviceID parses the {id} path parameter. It writes a 404 response and
// returns false if it is not a valid device ID.
func deviceID(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil || id == 0 {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: devices.ErrNotFound.Error()})
		return 0, false
	}
	return uint32(id), true
}

// writeDeviceError maps an error from the devices package to a JSON error
// response. Unexpected errors are logged and reported without details.
func writeDeviceError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if validation, ok := errors.AsType[*devices.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: validation.Message})
		return
	}
	switch {
	case errors.Is(err, devices.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: err.Error()})
	case errors.Is(err, devices.ErrNameTaken), errors.Is(err, devices.ErrNotIgnored):
		writeJSON(w, http.StatusConflict, errorResponse{Error: err.Error()})
	default:
		logger.Error("request failed", slog.Any("error", err))
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
	}
}
