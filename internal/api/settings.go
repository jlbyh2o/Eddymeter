package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jlbyh2o/Flowalyzer/internal/audit"
	"github.com/jlbyh2o/Flowalyzer/internal/config"
	"github.com/jlbyh2o/Flowalyzer/internal/settings"
)

// ServerInfo describes the running server for the settings page: what it
// listens on and which settings environment variables override.
type ServerInfo struct {
	// HTTPSAddr and HTTPAddr are the web UI's listen addresses. They are
	// bootstrap settings, shown read-only. HTTPAddr is empty when the HTTP
	// redirect is turned off.
	HTTPSAddr string
	HTTPAddr  string
	// FlowAddrsOverride holds the flow listen addresses set by
	// FLOWALYZER_FLOW_ADDRS, which take precedence over the saved setting.
	// It is nil when the variable is not set.
	FlowAddrsOverride []string
	// FlowListening returns the addresses the collector is listening on.
	FlowListening func() []string
	// FlowListenProblems explains why configured flow listen addresses
	// could not be opened, if any.
	FlowListenProblems func() []string
	// RetryFlowListen, if set, tries again to open the flow listen
	// addresses that could not be opened. It is called after each save
	// of the collection settings, even one that changes nothing.
	RetryFlowListen func()
}

// WithSettings adds the settings API. Any signed-in user can read the
// settings; only admins can change them. Each section is replaced as a
// whole, and the response is the same as GET /api/settings.
//
//	GET /api/settings                  every setting, limits, and server info
//	PUT /api/settings/organization     {"name": "...", "time_zone": "America/Denver"}
//	PUT /api/settings/retention        {"flow_days": 30, "hourly_days": 365}
//	PUT /api/settings/collection       {"listen_addrs": ["2055", ":4739"], "sflow_listen_addrs": ["6343"]}
//	PUT /api/settings/reference-data   {"geo_source": "dbip-lite"}
//	PUT /api/settings/export           {"raw_row_cap": 1000000}
//	PUT /api/settings/updates          {"check": true}
//	PUT /api/settings/audit            {"retention_days": 365}
//
// A retention change without hourly_days keeps the current hourly retention,
// and a collection change without sflow_listen_addrs the current sFlow ports.
// Saving the collection settings, even unchanged, also retries the flow
// ports that could not be opened.
//
// Invalid input gets 400 with a message per field:
//
//	{"error": "...", "fields": {"time_zone": "..."}}
func WithSettings(logger *slog.Logger, svc *settings.Service, info ServerInfo) Option {
	return func(rt *router) {
		get := func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, settingsResponseFor(svc.Get(), info))
		}
		rt.user(http.MethodGet, "/api/settings", get)
		rt.admin(http.MethodPut, "/api/settings/organization",
			updateSection(logger, info, svc, svc.SetOrganization))
		rt.admin(http.MethodPut, "/api/settings/retention",
			updateSection(logger, info, svc, svc.SetRetention))
		setCollection := func(ctx context.Context, c settings.Collection) (settings.Settings, error) {
			updated, err := svc.SetCollection(ctx, c)
			if err == nil && info.RetryFlowListen != nil {
				info.RetryFlowListen()
			}
			return updated, err
		}
		rt.admin(http.MethodPut, "/api/settings/collection",
			updateSection(logger, info, svc, setCollection))
		rt.admin(http.MethodPut, "/api/settings/reference-data",
			updateSection(logger, info, svc, svc.SetReferenceData))
		rt.admin(http.MethodPut, "/api/settings/export",
			updateSection(logger, info, svc, svc.SetExport))
		// A request without "check" keeps the current value.
		setUpdates := func(ctx context.Context, in updatesInput) (settings.Settings, error) {
			u := svc.Get().Updates
			if in.Check != nil {
				u.Check = *in.Check
			}
			return svc.SetUpdates(ctx, u)
		}
		rt.admin(http.MethodPut, "/api/settings/updates",
			updateSection(logger, info, svc, setUpdates))
		rt.admin(http.MethodPut, "/api/settings/audit",
			updateSection(logger, info, svc, svc.SetAudit))
	}
}

// updatesInput is the body of PUT /api/settings/updates.
type updatesInput struct {
	Check *bool `json:"check"`
}

type settingsResponse struct {
	Settings settings.Settings `json:"settings"`
	Limits   settingsLimits    `json:"limits"`
	Server   serverJSON        `json:"server"`
}

type settingsLimits struct {
	MaxOrganizationName  int `json:"max_organization_name"`
	MinFlowRetentionDays int `json:"min_flow_retention_days"`
	MaxFlowRetentionDays int `json:"max_flow_retention_days"`
	// Hourly retention must also be at least the flow retention.
	MinHourlyRetentionDays int                  `json:"min_hourly_retention_days"`
	MaxHourlyRetentionDays int                  `json:"max_hourly_retention_days"`
	MaxListenAddrs         int                  `json:"max_listen_addrs"`
	MaxRawRowCap           int                  `json:"max_raw_row_cap"`
	MinAuditRetentionDays  int                  `json:"min_audit_retention_days"`
	MaxAuditRetentionDays  int                  `json:"max_audit_retention_days"`
	GeoSources             []settings.GeoSource `json:"geo_sources"`
}

type serverJSON struct {
	HTTPSAddr string `json:"https_addr"`
	// HTTPAddr is empty when the HTTP redirect is turned off.
	HTTPAddr string `json:"http_addr"`
	// FlowAddrsEnv names the variable that overrides the flow listen
	// addresses; FlowAddrsOverride holds its value, or null.
	FlowAddrsEnv      string   `json:"flow_addrs_env"`
	FlowAddrsOverride []string `json:"flow_addrs_override"`
	// FlowListening are the addresses flows are received on now.
	FlowListening []string `json:"flow_listening"`
	// FlowListenProblems explains why configured addresses are missing
	// from FlowListening.
	FlowListenProblems []string `json:"flow_listen_problems"`
}

func settingsResponseFor(s settings.Settings, info ServerInfo) settingsResponse {
	listening, problems := []string{}, []string{}
	if info.FlowListening != nil {
		listening = info.FlowListening()
	}
	if info.FlowListenProblems != nil {
		problems = info.FlowListenProblems()
	}
	return settingsResponse{
		Settings: s,
		Limits: settingsLimits{
			MaxOrganizationName:    settings.MaxOrganizationName,
			MinFlowRetentionDays:   settings.MinFlowRetentionDays,
			MaxFlowRetentionDays:   settings.MaxFlowRetentionDays,
			MinHourlyRetentionDays: settings.MinHourlyRetentionDays,
			MaxHourlyRetentionDays: settings.MaxHourlyRetentionDays,
			MaxListenAddrs:         settings.MaxListenAddrs,
			MaxRawRowCap:           settings.MaxRawRowCap,
			MinAuditRetentionDays:  audit.MinRetentionDays,
			MaxAuditRetentionDays:  audit.MaxRetentionDays,
			GeoSources:             settings.GeoSources,
		},
		Server: serverJSON{
			HTTPSAddr:          info.HTTPSAddr,
			HTTPAddr:           info.HTTPAddr,
			FlowAddrsEnv:       config.EnvFlowAddrs,
			FlowAddrsOverride:  info.FlowAddrsOverride,
			FlowListening:      listening,
			FlowListenProblems: problems,
		},
	}
}

type settingsErrorResponse struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

// updateSection handles a PUT that replaces one settings section, and
// records the change in the audit log.
func updateSection[T any](logger *slog.Logger, info ServerInfo, svc *settings.Service,
	set func(context.Context, T) (settings.Settings, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var section T
		if !decodeJSON(w, r, &section) {
			return
		}
		old := svc.Get()
		updated, err := set(r.Context(), section)
		if err != nil {
			writeSettingsError(w, logger, err)
			return
		}
		recordSettingsChange(r, old, updated)
		writeJSON(w, http.StatusOK, settingsResponseFor(updated, info))
	}
}

func writeSettingsError(w http.ResponseWriter, logger *slog.Logger, err error) {
	if v, ok := errors.AsType[*settings.ValidationError](err); ok {
		msg := "Check the highlighted settings."
		if len(v.Fields) == 1 {
			for _, m := range v.Fields {
				msg = m
			}
		}
		writeJSON(w, http.StatusBadRequest, settingsErrorResponse{Error: msg, Fields: v.Fields})
		return
	}
	logger.Error("settings change failed", slog.Any("error", err))
	// Only admins can change settings, so the reason can be shown.
	if applyErr, ok := errors.AsType[*settings.ApplyError](err); ok {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: applyErr.Error()})
		return
	}
	writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
}
