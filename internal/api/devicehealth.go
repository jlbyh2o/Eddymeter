package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/health"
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
		}
		writeJSON(w, http.StatusOK, out)
	}
}
