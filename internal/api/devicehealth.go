package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/health"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
)

// healthSummaryJSON is a device's health status and the reasons for it.
type healthSummaryJSON struct {
	Status  health.Status `json:"status"`
	Reasons []string      `json:"reasons"`
}

func healthSummaryResponse(s health.Summary) *healthSummaryJSON {
	reasons := s.Reasons
	if reasons == nil {
		reasons = []string{}
	}
	return &healthSummaryJSON{Status: s.Status, Reasons: reasons}
}

type healthHintJSON struct {
	Kind          health.HintKind `json:"kind"`
	Severity      health.Severity `json:"severity"`
	Title         string          `json:"title"`
	Detail        string          `json:"detail"`
	Interfaces    []uint32        `json:"interfaces"`
	OtherDeviceID uint32          `json:"other_device_id,omitempty"`
	// Prefixes are the suggestions of a public_lan_prefixes hint.
	Prefixes []prefixSuggestionJSON `json:"prefixes,omitempty"`
}

// prefixSuggestionJSON is a prefix a hint suggests adding as an internal
// network.
type prefixSuggestionJSON struct {
	Prefix string `json:"prefix"`
	// Bytes is its transit traffic in the last hour, and Share that
	// traffic's share of the device's traffic, from 0 to 1.
	Bytes uint64  `json:"bytes"`
	Share float64 `json:"share"`
	// LabelName is a default name for a subnet label for it.
	LabelName string `json:"label_name"`
}

type ratePointJSON struct {
	Time           time.Time `json:"time"`
	FlowsPerSecond float64   `json:"flows_per_second"`
}

type samplingRateJSON struct {
	Rate      uint32    `json:"rate"`
	Records   uint64    `json:"records"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// deviceHealthJSON is GET /api/devices/{id}/health.
type deviceHealthJSON struct {
	healthSummaryJSON
	Device deviceJSON `json:"device"`
	// FlowRate is null when the history couldn't be read.
	FlowRate      []ratePointJSON    `json:"flow_rate"`
	SamplingRates []samplingRateJSON `json:"sampling_rates"`
	Hints         []healthHintJSON   `json:"hints"`
	// CheckedAt and Since are null when the traffic checks haven't run,
	// as for devices that aren't approved.
	CheckedAt    *time.Time `json:"checked_at"`
	Since        *time.Time `json:"since"`
	ChecksFailed bool       `json:"checks_failed"`
	// DismissedPrefixes are the prefixes an admin dismissed from the
	// device's public_lan_prefixes hint; empty for devices that derive
	// direction from interface roles.
	DismissedPrefixes []string `json:"dismissed_prefixes"`
}

func handleDeviceHealth(logger *slog.Logger, deviceHealth DeviceHealth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		rep, err := deviceHealth.Report(r.Context(), id)
		if err != nil {
			writeDeviceError(w, logger, err)
			return
		}
		out := deviceHealthJSON{
			healthSummaryJSON: *healthSummaryResponse(rep.Summary),
			Device:            deviceResponse(rep.Device),
			SamplingRates:     make([]samplingRateJSON, len(rep.SamplingRates)),
			Hints:             make([]healthHintJSON, len(rep.Hints)),
			CheckedAt:         optionalTime(rep.CheckedAt),
			Since:             optionalTime(rep.Since),
			ChecksFailed:      rep.ChecksFailed,
			DismissedPrefixes: make([]string, len(rep.DismissedPrefixes)),
		}
		for i, p := range rep.DismissedPrefixes {
			out.DismissedPrefixes[i] = p.String()
		}
		if rep.FlowRate != nil {
			out.FlowRate = make([]ratePointJSON, len(rep.FlowRate))
			for i, p := range rep.FlowRate {
				out.FlowRate[i] = ratePointJSON(p)
			}
		}
		for i, sr := range rep.SamplingRates {
			out.SamplingRates[i] = samplingRateJSON(sr)
		}
		for i, h := range rep.Hints {
			ifaces := h.Interfaces
			if ifaces == nil {
				ifaces = []uint32{}
			}
			out.Hints[i] = healthHintJSON{
				Kind: h.Kind, Severity: h.Severity, Title: h.Title, Detail: h.Detail,
				Interfaces: ifaces, OtherDeviceID: h.OtherDeviceID,
			}
			for _, p := range h.Prefixes {
				out.Hints[i].Prefixes = append(out.Hints[i].Prefixes, prefixSuggestionJSON{
					Prefix: p.Prefix.String(), Bytes: p.Bytes, Share: p.Share, LabelName: p.LabelName,
				})
			}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

type dismissPrefixRequest struct {
	Prefix string `json:"prefix"`
}

func handleDismissPrefix(logger *slog.Logger, svc *devices.Service, d PrefixDismissals) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		var req dismissPrefixRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		p, ok := parsePrefix(w, req.Prefix)
		if !ok {
			return
		}
		p, err := d.DismissPrefix(r.Context(), id, p)
		if err != nil {
			writePrefixError(w, logger, err)
			return
		}
		recordAudit(r, "device.dismiss_prefix", auditTarget("device", id),
			"Dismissed the suggestion to add %s as an internal network for %s", p, auditDevice(r, svc, id))
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleRestorePrefix(logger *slog.Logger, svc *devices.Service, d PrefixDismissals) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := deviceID(w, r)
		if !ok {
			return
		}
		p, ok := parsePrefix(w, r.PathValue("prefix"))
		if !ok {
			return
		}
		p, err := d.RestorePrefix(r.Context(), id, p)
		if err != nil {
			writePrefixError(w, logger, err)
			return
		}
		recordAudit(r, "device.restore_prefix", auditTarget("device", id),
			"Restored the suggestion to add %s as an internal network for %s", p, auditDevice(r, svc, id))
		w.WriteHeader(http.StatusNoContent)
	}
}

// auditDevice names a device in an audit summary: its address and name, or
// its ID if it was deleted meanwhile.
func auditDevice(r *http.Request, svc *devices.Service, id uint32) string {
	v, err := svc.Get(r.Context(), id)
	if err != nil {
		return fmt.Sprintf("device %d", id)
	}
	return fmt.Sprintf("device %s (%q)", v.Addr, v.Name)
}

// parsePrefix parses a network such as "2001:db8:1:2::/64", writing the
// error response if it isn't one.
func parsePrefix(w http.ResponseWriter, s string) (netip.Prefix, bool) {
	p, err := labels.ParseCIDR(s)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return netip.Prefix{}, false
	}
	return p, true
}

func writePrefixError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if v, ok := errors.AsType[*health.ValidationError](err); ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: v.Message})
		return
	}
	if errors.Is(err, health.ErrNoDismissals) {
		writeJSON(w, http.StatusNotImplemented, errorResponse{Error: err.Error()})
		return
	}
	writeDeviceError(w, logger, err)
}
