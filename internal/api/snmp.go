package api

import (
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/setuphelp"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// WithSNMP adds the SNMP API. Any signed-in user can see a device's SNMP
// settings and poll status, which never include the community or keys;
// changing, testing, and removing them is for admins, as are the commands
// that enable SNMP on a device, which echo the secrets they are given.
//
//	GET    /api/devices/{id}/snmp                settings, the latest poll, and the vendor detected
//	PUT    /api/devices/{id}/snmp                save settings; empty secrets keep the stored ones
//	DELETE /api/devices/{id}/snmp                remove settings and stop polling
//	POST   /api/devices/{id}/snmp/test           poll once with the given (unsaved) settings
//	POST   /api/exporter-setup/scripts/{guide}/snmp
//	                                             commands that enable read-only SNMP on a device;
//	                                             guide is a setuphelp.Guide ID, such as "mikrotik"
//	POST   /api/exporter-setup/mikrotik-snmp     the same for MikroTik RouterOS
func WithSNMP(logger *slog.Logger, svc *snmp.Service) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/devices/{id}/snmp", handleGetSNMP(logger, svc))
		rt.admin(http.MethodPut, "/api/devices/{id}/snmp", handleSaveSNMP(logger, svc))
		rt.admin(http.MethodDelete, "/api/devices/{id}/snmp", handleDeleteSNMP(logger, svc))
		rt.admin(http.MethodPost, "/api/devices/{id}/snmp/test", handleTestSNMP(logger, svc))
		rt.admin(http.MethodPost, "/api/exporter-setup/scripts/{guide}/snmp", handleScriptSNMP(logger, ""))
		rt.admin(http.MethodPost, "/api/exporter-setup/mikrotik-snmp", handleScriptSNMP(logger, setuphelp.MikroTik.ID))
	}
}

type snmpSettingsJSON struct {
	// Configured is false for a device without SNMP settings.
	Configured bool         `json:"configured"`
	Enabled    bool         `json:"enabled"`
	Version    snmp.Version `json:"version"`
	Port       uint16       `json:"port"`
	// Target is the address polled; "" means the device's address.
	Target        string             `json:"target"`
	SecurityLevel snmp.SecurityLevel `json:"security_level"`
	Username      string             `json:"username"`
	AuthProtocol  snmp.AuthProtocol  `json:"auth_protocol"`
	PrivProtocol  snmp.PrivProtocol  `json:"priv_protocol"`
	// The secrets themselves are never returned, only whether they are set.
	CommunitySet bool `json:"community_set"`
	AuthKeySet   bool `json:"auth_key_set"`
	PrivKeySet   bool `json:"priv_key_set"`
	// The latest poll. Times are null until they happen; NextPoll is null
	// while polling is off.
	LastPoll        *time.Time `json:"last_poll"`
	LastSuccess     *time.Time `json:"last_success"`
	LastError       string     `json:"last_error"`
	Interfaces      int        `json:"interfaces"`
	NextPoll        *time.Time `json:"next_poll"`
	IntervalSeconds int        `json:"interval_seconds"`
	UpdatedAt       *time.Time `json:"updated_at"`
	// Detected is what the device's SNMP agent says about itself; null
	// until a poll reads it.
	Detected *detectedJSON `json:"detected"`
}

// detectedJSON is a device's vendor as detected over SNMP.
type detectedJSON struct {
	// Vendor is the vendor's name, such as "MikroTik RouterOS"; "" if the
	// vendor table doesn't know the device.
	Vendor string `json:"vendor"`
	// Guide is the ID of the device guide for the vendor, as in the web
	// UI's guide registry; "" if there is none.
	Guide       string `json:"guide"`
	SysObjectID string `json:"sys_object_id"`
	SysDescr    string `json:"sys_descr"`
}

func detectedResponse(sys snmp.System) *detectedJSON {
	if sys == (snmp.System{}) {
		return nil
	}
	vendor, _ := sys.Vendor()
	return &detectedJSON{Vendor: vendor.Name, Guide: vendor.Guide, SysObjectID: sys.ObjectID, SysDescr: sys.Descr}
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func snmpResponse(v snmp.View, interval time.Duration) snmpSettingsJSON {
	out := snmpSettingsJSON{
		Configured: v.Configured, Enabled: v.Enabled, Version: v.Version, Port: v.Port,
		SecurityLevel: v.SecurityLevel, Username: v.Username,
		AuthProtocol: v.AuthProtocol, PrivProtocol: v.PrivProtocol,
		CommunitySet: v.HasCommunity, AuthKeySet: v.HasAuthKey, PrivKeySet: v.HasPrivKey,
		LastPoll: optionalTime(v.Status.LastPoll), LastSuccess: optionalTime(v.Status.LastSuccess),
		LastError: v.Status.LastError, Interfaces: v.Status.Interfaces,
		NextPoll: optionalTime(v.NextPoll), IntervalSeconds: int(interval / time.Second),
		UpdatedAt: optionalTime(v.UpdatedAt), Detected: detectedResponse(v.Status.System),
	}
	if v.Target.IsValid() {
		out.Target = v.Target.String()
	}
	return out
}

// snmpSettingsRequest is the settings form. Empty secrets keep the stored
// ones; port 0 means 161.
type snmpSettingsRequest struct {
	Enabled       bool               `json:"enabled"`
	Version       snmp.Version       `json:"version"`
	Port          uint16             `json:"port"`
	Target        string             `json:"target"`
	Community     string             `json:"community"`
	SecurityLevel snmp.SecurityLevel `json:"security_level"`
	Username      string             `json:"username"`
	AuthProtocol  snmp.AuthProtocol  `json:"auth_protocol"`
	AuthKey       string             `json:"auth_key"`
	PrivProtocol  snmp.PrivProtocol  `json:"priv_protocol"`
	PrivKey       string             `json:"priv_key"`
}

func (r snmpSettingsRequest) settings() (snmp.Settings, error) {
	s := snmp.Settings{
		Enabled: r.Enabled, Port: r.Port,
		Credentials: snmp.Credentials{
			Version: r.Version, Community: r.Community, SecurityLevel: r.SecurityLevel, Username: r.Username,
			AuthProtocol: r.AuthProtocol, AuthKey: r.AuthKey, PrivProtocol: r.PrivProtocol, PrivKey: r.PrivKey,
		},
	}
	if t := strings.TrimSpace(r.Target); t != "" {
		addr, err := netip.ParseAddr(t)
		if err != nil {
			return snmp.Settings{}, &snmp.ValidationError{Message: "the SNMP address is not an IP address"}
		}
		s.Target = addr
	}
	return s, nil
}

func handleGetSNMP(logger *slog.Logger, svc *snmp.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		v, err := svc.Get(r.Context(), id)
		if err != nil {
			writeSNMPError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, snmpResponse(v, svc.Interval()))
	}
}

func handleSaveSNMP(logger *slog.Logger, svc *snmp.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		var req snmpSettingsRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		settings, err := req.settings()
		if err == nil {
			var v snmp.View
			if v, err = svc.Save(r.Context(), id, settings); err == nil {
				recordAudit(r, "snmp.save", auditTarget("device", id), "Saved the SNMP settings: %s", snmpSummary(v, req))
				writeJSON(w, http.StatusOK, snmpResponse(v, svc.Interval()))
				return
			}
		}
		writeSNMPError(w, logger, err)
	}
}

func handleDeleteSNMP(logger *slog.Logger, svc *snmp.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		if err := svc.Delete(r.Context(), id); err != nil {
			writeSNMPError(w, logger, err)
			return
		}
		recordAudit(r, "snmp.delete", auditTarget("device", id), "Removed the SNMP settings and stopped polling")
		w.WriteHeader(http.StatusNoContent)
	}
}

type snmpInterfaceJSON struct {
	IfIndex     uint32 `json:"ifindex"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Speed is in bits per second; 0 means unknown.
	Speed uint64 `json:"speed"`
}

type snmpTestResponse struct {
	Interfaces []snmpInterfaceJSON `json:"interfaces"`
}

func handleTestSNMP(logger *slog.Logger, svc *snmp.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		var req snmpSettingsRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		settings, err := req.settings()
		if err != nil {
			writeSNMPError(w, logger, err)
			return
		}
		found, err := svc.Test(r.Context(), id, settings)
		if err != nil {
			writeSNMPError(w, logger, err)
			return
		}
		resp := snmpTestResponse{Interfaces: make([]snmpInterfaceJSON, len(found.Interfaces))}
		for i, f := range found.Interfaces {
			resp.Interfaces[i] = snmpInterfaceJSON{IfIndex: f.IfIndex, Name: f.Name, Description: f.Description, Speed: f.Speed}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// snmpScriptRequest asks for a guide's SNMP commands. Address is this
// server's address as the device sees it; empty means the best guess.
// Empty secrets are written as placeholders.
type snmpScriptRequest struct {
	Address string `json:"address"`
	// DeviceID is the device the commands are for, if any.
	DeviceID int64 `json:"device_id"`
	snmpSettingsRequest
}

type snmpScriptResponse struct {
	Address string `json:"address"`
	Setup   string `json:"setup"`
	// Restrict locks down the access the device grants by default, such as
	// RouterOS's "public" community. It is empty if there is none.
	Restrict string `json:"restrict"`
	Undo     string `json:"undo"`
	Verify   string `json:"verify"`
	// Placeholders is true when a community or key was missing and the
	// commands contain a placeholder for it.
	Placeholders bool `json:"placeholders"`
}

// handleScriptSNMP returns the SNMP commands of the guide with the given
// ID, or, if id is empty, of the guide in the path.
func handleScriptSNMP(logger *slog.Logger, id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		guideID := id
		if guideID == "" {
			guideID = r.PathValue("guide")
		}
		guide, ok := setuphelp.LookupGuide(guideID)
		if !ok || guide.SNMP == nil {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "there are no SNMP commands for this device type"})
			return
		}
		var req snmpScriptRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		var addr netip.Addr
		if strings.TrimSpace(req.Address) != "" {
			var err error
			if addr, err = setuphelp.ParseAddress(req.Address); err != nil {
				writeSetupError(w, logger, err)
				return
			}
		} else {
			addrs, err := setuphelp.ServerAddresses(requestLocalAddr(r))
			if err != nil {
				writeSetupError(w, logger, err)
				return
			}
			if len(addrs) == 0 {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "this server has no usable address; enter one"})
				return
			}
			addr = addrs[0].Addr
		}
		s := req.snmpSettingsRequest
		script, err := guide.SNMP(setuphelp.SNMPOptions{
			Addr:     addr,
			DeviceID: req.DeviceID,
			Credentials: snmp.Credentials{
				Version: s.Version, Community: s.Community, SecurityLevel: s.SecurityLevel, Username: s.Username,
				AuthProtocol: s.AuthProtocol, AuthKey: s.AuthKey, PrivProtocol: s.PrivProtocol, PrivKey: s.PrivKey,
			},
		})
		if err != nil {
			writeSetupError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, snmpScriptResponse{
			Address: addr.String(), Setup: script.Setup, Restrict: script.Restrict,
			Undo: script.Undo, Verify: script.Verify, Placeholders: script.Placeholders,
		})
	}
}

// writeSNMPError maps an error from the snmp package to a JSON error
// response. A failed test poll is 422, with the reason in the message.
func writeSNMPError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if v, ok := errors.AsType[*snmp.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: v.Message})
		return
	}
	if p, ok := errors.AsType[*snmp.PollError](err); ok {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: p.Message})
		return
	}
	if errors.Is(err, snmp.ErrNotConfigured) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: err.Error()})
		return
	}
	writeDeviceError(w, logger, err)
}
