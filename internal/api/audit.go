package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/audit"
	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
	"github.com/jlbyh2o/Flowalyzer/internal/labels"
	"github.com/jlbyh2o/Flowalyzer/internal/savedviews"
	"github.com/jlbyh2o/Flowalyzer/internal/settings"
	"github.com/jlbyh2o/Flowalyzer/internal/snmp"
)

// auditTimeout bounds writing one audit entry. The write doesn't stop when
// the client goes away, so a change that was made is always recorded.
const auditTimeout = 5 * time.Second

// WithAudit records configuration changes and sign-ins in the audit log,
// and adds the admin-only audit log API:
//
//	GET /api/audit-log?actor=alice&action=device.&since=...&until=...&cursor=...&limit=50
//
// since and until are RFC 3339 times; until is exclusive. The response
// lists entries newest first, with the cursor for the next page, which is
// "" on the last page:
//
//	{"entries": [{"id": 1, "time": "...", "actor_id": 2, "actor_name": "alice",
//	  "client_addr": "192.0.2.10", "action": "device.approve",
//	  "target_type": "device", "target_id": "3", "summary": "..."}],
//	 "next_cursor": "..."}
func WithAudit(logger *slog.Logger, svc *audit.Service) Option {
	return func(rt *router) {
		rt.audit = &auditRecorder{svc: svc, logger: logger}
		rt.admin(http.MethodGet, "/api/audit-log", handleListAudit(logger, svc))
	}
}

// auditRecorder writes the audit entries of API requests. It travels in
// the request context, so handlers record with one call and need no extra
// parameters.
type auditRecorder struct {
	svc    *audit.Service
	logger *slog.Logger
}

type auditContextKey struct{}

// middleware makes the recorder available to recordAudit.
func (a *auditRecorder) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), auditContextKey{}, a)))
	})
}

// recordAudit records an action by the signed-in user. The summary is
// format with args, as in fmt.Sprintf; it must never include secrets.
// Failures are logged, not returned: the change was already made.
func recordAudit(r *http.Request, action string, target audit.Target, format string, args ...any) {
	user, _ := auth.UserFromContext(r.Context())
	recordAuditAs(r, audit.Actor{ID: user.ID, Name: user.Username}, action, target, format, args...)
}

// recordAuditAs records an action by actor, for requests without a
// signed-in user, such as sign-ins.
func recordAuditAs(r *http.Request, actor audit.Actor, action string, target audit.Target, format string, args ...any) {
	rec, ok := r.Context().Value(auditContextKey{}).(*auditRecorder)
	if !ok {
		return
	}
	summary := format
	if len(args) > 0 {
		summary = fmt.Sprintf(format, args...)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), auditTimeout)
	defer cancel()
	err := rec.svc.Record(ctx, audit.Entry{
		ActorID:    actor.ID,
		ActorName:  actor.Name,
		ClientAddr: clientAddr(r),
		Action:     action,
		TargetType: target.Type,
		TargetID:   target.ID,
		Summary:    summary,
	})
	if err != nil {
		rec.logger.Error("could not record an audit log entry", slog.String("action", action), slog.Any("error", err))
	}
}

// clientAddr returns the address a request came from: the connection's
// remote address, as sign-in throttling uses. Flowalyzer is meant to be
// reached directly, so forwarding headers are not trusted.
func clientAddr(r *http.Request) netip.Addr {
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap().WithZone("")
}

// auditTarget names what an action was performed on.
func auditTarget[ID int64 | uint32 | string](typ string, id ID) audit.Target {
	return audit.Target{Type: typ, ID: fmt.Sprint(id)}
}

// recordFailedSignIn records a sign-in that failed because of a wrong
// username or password. The username typed is kept only if an account has
// it: people sometimes type a password into the username box, and that
// must not reach the audit log.
func recordFailedSignIn(r *http.Request, authn *auth.Service, typed string) {
	name := auth.NormalizeUsername(typed)
	if users, err := authn.ListUsers(r.Context()); err == nil {
		for _, u := range users {
			if u.Username == name {
				recordAuditAs(r, audit.Actor{Name: u.Username}, "auth.login_failed", auditTarget("user", u.ID),
					"Sign-in failed: wrong password")
				return
			}
		}
	}
	recordAuditAs(r, audit.Actor{}, "auth.login_failed", noTarget, "Sign-in failed: unknown username")
}

// auditActor returns the audit actor for a user.
func auditActor(u auth.User) audit.Actor {
	return audit.Actor{ID: u.ID, Name: u.Username}
}

// usernameFor returns the username of the account with the given ID, or
// "#id" if it can't be found, for audit summaries.
func usernameFor(r *http.Request, authn *auth.Service, id int64) string {
	if users, err := authn.ListUsers(r.Context()); err == nil {
		for _, u := range users {
			if u.ID == id {
				return u.Username
			}
		}
	}
	return "#" + strconv.FormatInt(id, 10)
}

// userUpdateSummary describes an account change for the audit log.
func userUpdateSummary(u auth.User, req updateUserRequest) string {
	var parts []string
	if req.Role != nil {
		parts = append(parts, fmt.Sprintf("role set to %s", u.Role))
	}
	if req.DisplayName != nil {
		parts = append(parts, fmt.Sprintf("display name set to %q", u.DisplayName))
	}
	if len(parts) == 0 {
		return "no changes"
	}
	return strings.Join(parts, ", ")
}

func twoFactorPolicySummary(required bool) string {
	if required {
		return "Required two-factor authentication for every user"
	}
	return "Stopped requiring two-factor authentication for every user"
}

// interfaceTarget names an interface as an audit target: "device:ifIndex".
func interfaceTarget(key interfaces.Key) audit.Target {
	return audit.Target{Type: "interface", ID: fmt.Sprintf("%d:%d", key.DeviceID, key.IfIndex)}
}

// interfaceRenameSummary describes an interface's new name.
func interfaceRenameSummary(in interfaces.Interface) string {
	where := fmt.Sprintf("ifIndex %d on device %d", in.IfIndex, in.DeviceID)
	if in.Name == "" {
		return "Removed the name of interface " + where
	}
	return fmt.Sprintf("Named interface %s %q", where, in.Name)
}

// deviceLabel describes a device for audit summaries, such as
// `192.0.2.1 ("Edge router")`, or "" if it is unknown.
func deviceLabel(v devices.View) string {
	if !v.Addr.IsValid() {
		return ""
	}
	if v.Name == "" {
		return v.Addr.String()
	}
	return fmt.Sprintf("%s (%q)", v.Addr, v.Name)
}

// interfaceLabel describes an interface for audit summaries.
func interfaceLabel(in interfaces.Interface) string {
	if name := in.DisplayName(); name != "" {
		return fmt.Sprintf("%q (ifIndex %d) on device %d", name, in.IfIndex, in.DeviceID)
	}
	return fmt.Sprintf("ifIndex %d on device %d", in.IfIndex, in.DeviceID)
}

func labelTarget(l labels.Label) audit.Target { return auditTarget("subnet_label", l.ID) }

// prefixList lists networks for audit summaries, such as
// "10.0.20.0/24, 2001:db8:20::/48". Long lists are cut short when recorded.
func prefixList(ps []netip.Prefix) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = p.String()
	}
	return strings.Join(s, ", ")
}

// snmpSummary describes saved SNMP settings for the audit log. It says
// which secrets were replaced, never what they are.
func snmpSummary(v snmp.View, req snmpSettingsRequest) string {
	parts := []string{string(v.Version)}
	if v.Version == snmp.V3 {
		parts = append(parts, string(v.SecurityLevel), fmt.Sprintf("user %q", v.Username))
	}
	target := "the device address"
	if v.Target.IsValid() {
		target = v.Target.String()
	}
	parts = append(parts, fmt.Sprintf("%s port %d", target, v.Port))
	if v.Enabled {
		parts = append(parts, "polling on")
	} else {
		parts = append(parts, "polling off")
	}
	for _, secret := range []struct {
		given bool
		name  string
	}{
		{req.Community != "", "new community"},
		{req.AuthKey != "", "new authentication key"},
		{req.PrivKey != "", "new privacy key"},
	} {
		if secret.given {
			parts = append(parts, secret.name)
		}
	}
	return strings.Join(parts, ", ")
}

// recordViewChange records a change to a saved view if the view is shared.
// Personal views are not configuration other users see, so their changes
// are not recorded. format describes the change, given the view's name.
func recordViewChange(r *http.Request, action string, v savedviews.View, format string) {
	if v.ID == 0 || !v.Shared {
		return
	}
	recordAudit(r, action, auditTarget("saved_view", v.ID), format, v.Name)
}

// recordViewUpdate records an update that shares a saved view, unshares
// it, or changes a shared view. A zero old view means the view before the
// update is unknown.
func recordViewUpdate(r *http.Request, old, v savedviews.View) {
	target := auditTarget("saved_view", v.ID)
	switch {
	case old.ID == 0:
		recordViewChange(r, "saved_view.update", v, "Updated shared view %q")
	case !old.Shared && v.Shared:
		recordAudit(r, "saved_view.share", target, "Shared view %q", v.Name)
	case old.Shared && !v.Shared:
		recordAudit(r, "saved_view.unshare", target, "Made shared view %q personal", v.Name)
	case v.Shared && old.Name != v.Name:
		recordAudit(r, "saved_view.update", target, "Renamed shared view %q to %q", old.Name, v.Name)
	case v.Shared:
		recordAudit(r, "saved_view.update", target, "Updated shared view %q", v.Name)
	}
}

// noTarget is for actions that are not performed on one thing, such as a
// sign-in.
var noTarget = audit.Target{}

type auditEntryJSON struct {
	ID         int64     `json:"id"`
	Time       time.Time `json:"time"`
	ActorID    *int64    `json:"actor_id"`
	ActorName  string    `json:"actor_name"`
	ClientAddr string    `json:"client_addr"`
	Action     string    `json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	Summary    string    `json:"summary"`
}

type auditPageJSON struct {
	Entries    []auditEntryJSON `json:"entries"`
	NextCursor string           `json:"next_cursor"`
}

func handleListAudit(logger *slog.Logger, svc *audit.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		params := r.URL.Query()
		q := audit.Query{Actor: params.Get("actor"), ActionPrefix: params.Get("action")}
		var err error
		if q.Since, err = queryTime(params.Get("since")); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "since must be an RFC 3339 time"})
			return
		}
		if q.Until, err = queryTime(params.Get("until")); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "until must be an RFC 3339 time"})
			return
		}
		if q.Before, err = audit.ParseCursor(params.Get("cursor")); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
			return
		}
		if s := params.Get("limit"); s != "" {
			if q.Limit, err = strconv.Atoi(s); err != nil || q.Limit < 1 {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: "limit must be a positive number"})
				return
			}
		}
		page, err := svc.List(r.Context(), q)
		if err != nil {
			logger.Error("list audit log", slog.Any("error", err))
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
			return
		}
		out := auditPageJSON{Entries: make([]auditEntryJSON, len(page.Entries)), NextCursor: page.Next.String()}
		for i, e := range page.Entries {
			out.Entries[i] = auditEntryJSON{
				ID: e.ID, Time: e.Time, ActorName: e.ActorName, Action: e.Action,
				TargetType: e.TargetType, TargetID: e.TargetID, Summary: e.Summary,
			}
			if e.ActorID != 0 {
				out.Entries[i].ActorID = &e.ActorID
			}
			if e.ClientAddr.IsValid() {
				out.Entries[i].ClientAddr = e.ClientAddr.String()
			}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// queryTime parses an optional RFC 3339 time.
func queryTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	// An unencoded "+" in a time zone offset arrives as a space.
	return time.Parse(time.RFC3339Nano, strings.ReplaceAll(s, " ", "+"))
}

// recordSettingsChange records a change to a settings section, named by
// the last element of the request path, such as "reference-data". It
// records nothing if the settings did not change.
func recordSettingsChange(r *http.Request, old, next settings.Settings) {
	changes := settingsChanges(old, next)
	if len(changes) == 0 {
		return
	}
	section := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
	section = strings.ReplaceAll(section, "-", "_")
	recordAudit(r, "settings."+section, auditTarget("settings", section),
		"Changed %s", strings.Join(changes, "; "))
}

// maxSettingValue is the longest setting value an audit summary shows.
const maxSettingValue = 120

// settingsChanges describes each setting that differs between old and
// next, as "name: old → new". A setting whose name suggests a secret (key,
// secret, password, token, or community) is listed as changed without its
// values, so a secret added to the settings later never reaches the audit
// log.
func settingsChanges(old, next settings.Settings) []string {
	a, b := settingsFields(old), settingsFields(next)
	var changes []string
	for _, section := range slices.Sorted(maps.Keys(b)) {
		for _, name := range slices.Sorted(maps.Keys(b[section])) {
			before, after := a[section][name], b[section][name]
			if bytes.Equal(before, after) {
				continue
			}
			if secretSetting(name) {
				changes = append(changes, name+" changed")
				continue
			}
			changes = append(changes, fmt.Sprintf("%s: %s → %s", name, settingValue(before), settingValue(after)))
		}
	}
	return changes
}

// settingsFields flattens settings to their JSON values by section and
// field name.
func settingsFields(s settings.Settings) map[string]map[string]json.RawMessage {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil // Not reached: settings are plain data.
	}
	var out map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func secretSetting(name string) bool {
	name = strings.ToLower(name)
	for _, word := range []string{"key", "secret", "password", "token", "community", "credential"} {
		if strings.Contains(name, word) {
			return true
		}
	}
	return false
}

func settingValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "(none)"
	}
	s := string(raw)
	if r := []rune(s); len(r) > maxSettingValue {
		s = string(r[:maxSettingValue-1]) + "…"
	}
	return s
}
