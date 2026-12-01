// Package settings holds the application settings that admins change in the
// web UI: the organization's name and time zone, flow retention, the flow
// listener addresses, the reference data source and its credentials, the raw
// export row cap, whether to check for new releases, and how long the audit
// log is kept.
//
// Settings are stored in PostgreSQL's settings table, one JSON value per key,
// and cached in memory by a Service. Secrets, such as a MaxMind license key,
// are encrypted before they are stored. Values that were never saved take their
// defaults. Each change is validated, applied to the running components (for
// example, the flows table TTL or the collector's sockets), and only then
// saved, so a change that can't take effect is rejected without being stored.
//
// Bootstrap settings that are needed before the databases can be reached,
// such as the web UI ports, are environment variables; see package config.
package settings

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jlbyh2o/Eddymeter/internal/audit"
	"github.com/jlbyh2o/Eddymeter/internal/config"
	"github.com/jlbyh2o/Eddymeter/internal/refdata"
	"github.com/jlbyh2o/Eddymeter/internal/store/clickhouse"
	"github.com/jlbyh2o/Eddymeter/internal/store/postgres"

	// Embed the time zone database, so time zones are validated and used
	// the same way on every host, including minimal container images.
	_ "time/tzdata"
)

// Settings holds every setting, grouped in sections as the UI shows them.
type Settings struct {
	Organization  Organization  `json:"organization"`
	Retention     Retention     `json:"retention"`
	Collection    Collection    `json:"collection"`
	ReferenceData ReferenceData `json:"reference_data"`
	Export        Export        `json:"export"`
	Updates       Updates       `json:"updates"`
	Audit         Audit         `json:"audit"`
}

// Organization describes the organization the install belongs to.
type Organization struct {
	// Name is shown in the UI. It may be empty.
	Name string `json:"name"`
	// TimeZone is the IANA name of the time zone times are shown in, such
	// as "America/Denver". Empty means not set: the UI then uses each
	// browser's time zone, and the server uses UTC.
	TimeZone string `json:"time_zone"`
}

// Location returns the organization's time zone, or UTC if it is not set.
func (o Organization) Location() *time.Location {
	if o.TimeZone == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(o.TimeZone)
	if err != nil {
		return time.UTC // Not reached: the name was validated.
	}
	return loc
}

// Retention says how long flow data is kept.
type Retention struct {
	// FlowDays is how many days raw flow records are kept.
	FlowDays int `json:"flow_days"`
	// HourlyDays is how many days hourly traffic totals are kept. It is at
	// least FlowDays.
	HourlyDays int `json:"hourly_days"`
}

// Collection configures flow collection.
//
// Every listener accepts every supported protocol (NetFlow v5, v9, IPFIX,
// and sFlow v5), detected per packet. The two lists exist so each protocol
// gets its standard port by default and the UI can say which port is for
// what.
type Collection struct {
	// ListenAddrs are the UDP addresses that receive NetFlow and IPFIX, in
	// host:port form, where an empty host means every address, such as
	// ":2055" or "192.0.2.1:4739". There is at least one.
	ListenAddrs []string `json:"listen_addrs"`
	// SFlowListenAddrs are the UDP addresses that receive sFlow, in the
	// same form, such as ":6343". It may be empty, which closes the sFlow
	// port. No port is in both lists.
	SFlowListenAddrs []string `json:"sflow_listen_addrs"`
}

// Clone returns a deep copy.
func (c Collection) Clone() Collection {
	c.ListenAddrs = slices.Clone(c.ListenAddrs)
	c.SFlowListenAddrs = slices.Clone(c.SFlowListenAddrs)
	return c
}

// AllListenAddrs returns every flow listen address: ListenAddrs, then
// SFlowListenAddrs.
func (c Collection) AllListenAddrs() []string {
	return slices.Concat(c.ListenAddrs, c.SFlowListenAddrs)
}

// ReferenceData configures where AS and country data comes from.
//
// The license key and the tokens are secrets: they are stored encrypted and
// never written as JSON. The JSON form says only whether each is set, as
// maxmind_license_key_set, ipinfo_token_set, and ip2location_token_set.
type ReferenceData struct {
	// GeoSource names the AS and country data source; see GeoSources.
	GeoSource string `json:"geo_source"`
	// MaxMindAccountID is the numeric MaxMind account ID, needed with the
	// license key for MaxMind GeoLite downloads.
	MaxMindAccountID string `json:"maxmind_account_id"`
	// MaxMindLicenseKey is the MaxMind license key.
	MaxMindLicenseKey string `json:"-"`
	// IPinfoToken is the IPinfo access token, needed for IPinfo Lite
	// downloads.
	IPinfoToken string `json:"-"`
	// IP2LocationToken is the IP2Location download token, needed for
	// IP2Location LITE downloads.
	IP2LocationToken string `json:"-"`
}

// MarshalJSON writes the settings without their secrets, saying instead
// whether each is set.
func (r ReferenceData) MarshalJSON() ([]byte, error) {
	type plain ReferenceData
	return json.Marshal(struct {
		plain
		MaxMindLicenseKeySet bool `json:"maxmind_license_key_set"`
		IPinfoTokenSet       bool `json:"ipinfo_token_set"`
		IP2LocationTokenSet  bool `json:"ip2location_token_set"`
	}{plain(r), r.MaxMindLicenseKey != "", r.IPinfoToken != "", r.IP2LocationToken != ""})
}

// Export configures CSV exports.
type Export struct {
	// RawRowCap is the most flow records a raw CSV export contains.
	RawRowCap int `json:"raw_row_cap"`
}

// Updates configures the check for new Eddymeter releases.
type Updates struct {
	// Check turns on the daily check for a new release, which admins are
	// told about in the UI. When off, no requests are made.
	Check bool `json:"check"`
}

// Audit configures the audit log.
type Audit struct {
	// RetentionDays is how many days audit log entries are kept.
	RetentionDays int `json:"retention_days"`
}

// GeoSource describes an AS and country data source.
type GeoSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AS and country data sources.
const (
	// GeoSourceDBIPLite is DB-IP's free Lite databases, which need no
	// account.
	GeoSourceDBIPLite = refdata.SourceDBIPLite
	// GeoSourceMaxMind is MaxMind's free GeoLite databases, which need an
	// account ID and license key.
	GeoSourceMaxMind = refdata.SourceMaxMind
	// GeoSourceIPinfo is IPinfo's free Lite database, which needs an
	// access token.
	GeoSourceIPinfo = refdata.SourceIPinfo
	// GeoSourceIP2Location is IP2Location's free LITE databases, which
	// need a download token.
	GeoSourceIP2Location = refdata.SourceIP2Location
)

// GeoSources lists the supported AS and country data sources.
var GeoSources = func() []GeoSource {
	var out []GeoSource
	for _, src := range refdata.Sources() {
		out = append(out, GeoSource{ID: src.ID, Name: src.Name})
	}
	return out
}()

// Limits.
const (
	// MaxOrganizationName is the longest organization name, in characters.
	MaxOrganizationName = 100
	// MaxListenAddrs is the most flow listener addresses.
	MaxListenAddrs = 16
	// DefaultRawRowCap is the default raw export row cap.
	DefaultRawRowCap = 1_000_000
	// MaxRawRowCap is the largest raw export row cap.
	MaxRawRowCap = 100_000_000
	// MaxCredentialLength is the longest MaxMind account ID, license key,
	// or IPinfo or IP2Location token, in bytes.
	MaxCredentialLength = 200
	// MinFlowRetentionDays and MaxFlowRetentionDays bound flow retention.
	MinFlowRetentionDays = 1
	MaxFlowRetentionDays = clickhouse.MaxFlowRetentionDays
	// MinHourlyRetentionDays and MaxHourlyRetentionDays bound hourly
	// retention, which also can't be shorter than flow retention.
	MinHourlyRetentionDays = 7
	MaxHourlyRetentionDays = clickhouse.MaxHourlyRetentionDays
)

// Defaults returns the settings used for values that were never saved.
func Defaults() Settings {
	return Settings{
		Retention: Retention{
			FlowDays:   clickhouse.DefaultFlowRetentionDays,
			HourlyDays: clickhouse.DefaultHourlyRetentionDays,
		},
		Collection: Collection{
			ListenAddrs:      slices.Clone(config.DefaultFlowAddrs),
			SFlowListenAddrs: slices.Clone(config.DefaultSFlowAddrs),
		},
		ReferenceData: ReferenceData{GeoSource: GeoSourceDBIPLite},
		Export:        Export{RawRowCap: DefaultRawRowCap},
		Updates:       Updates{Check: true},
		Audit:         Audit{RetentionDays: audit.DefaultRetentionDays},
	}
}

// Clone returns a deep copy.
func (s Settings) Clone() Settings {
	s.Collection = s.Collection.Clone()
	return s
}

// Equal reports whether two settings are the same.
func (s Settings) Equal(o Settings) bool {
	return s.Organization == o.Organization &&
		s.Retention == o.Retention &&
		slices.Equal(s.Collection.ListenAddrs, o.Collection.ListenAddrs) &&
		slices.Equal(s.Collection.SFlowListenAddrs, o.Collection.SFlowListenAddrs) &&
		s.ReferenceData == o.ReferenceData &&
		s.Export == o.Export &&
		s.Updates == o.Updates &&
		s.Audit == o.Audit
}

// ValidationError reports invalid settings. Fields maps each invalid field,
// by its JSON name within its section (such as "time_zone"), to a message
// meant for the user.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string {
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range e.Fields {
			if !yield(k) {
				return
			}
		}
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + e.Fields[k]
	}
	return "invalid settings: " + strings.Join(parts, "; ")
}

// FieldError returns a ValidationError for one field.
func FieldError(field, message string) *ValidationError {
	return &ValidationError{Fields: map[string]string{field: message}}
}

// field describes one stored setting.
type field struct {
	// key is the settings table key.
	key string
	// name is the JSON name within its section, used in validation errors.
	name string
	// ptr returns a pointer to the value in s, for JSON encoding.
	ptr func(s *Settings) any
	// normalize cleans up the value in s and returns a message if it is
	// invalid.
	normalize func(s *Settings) string
	// repair, if set, fixes a saved value that is no longer valid, when a
	// better fix than the default exists. It reports whether it changed s.
	repair func(s *Settings) bool
	// secret marks a string value that is stored encrypted.
	secret bool
}

// Setting keys in the settings table.
const (
	KeyOrganizationName    = "organization_name"
	KeyTimeZone            = "time_zone"
	KeyFlowRetentionDays   = postgres.SettingFlowRetentionDays
	KeyHourlyRetentionDays = "hourly_retention_days"
	KeyFlowListenAddrs     = "flow_listen_addrs"
	KeySFlowListenAddrs    = "sflow_listen_addrs"
	KeyGeoSource           = "geo_source"
	KeyMaxMindAccountID    = "maxmind_account_id"
	KeyMaxMindLicenseKey   = "maxmind_license_key"
	KeyIPinfoToken         = "ipinfo_token"
	KeyIP2LocationToken    = "ip2location_token"
	KeyRawExportRowCap     = "raw_export_row_cap"
	KeyCheckForUpdates     = "check_for_updates"
	KeyAuditRetentionDays  = "audit_retention_days"
)

// Fields by section.
var (
	organizationFields = []field{
		{key: KeyOrganizationName, name: "name",
			ptr: func(s *Settings) any { return &s.Organization.Name },
			normalize: func(s *Settings) string {
				var msg string
				s.Organization.Name, msg = normalizeName(s.Organization.Name)
				return msg
			}},
		{key: KeyTimeZone, name: "time_zone",
			ptr: func(s *Settings) any { return &s.Organization.TimeZone },
			normalize: func(s *Settings) string {
				var msg string
				s.Organization.TimeZone, msg = normalizeTimeZone(s.Organization.TimeZone)
				return msg
			}},
	}
	retentionFields = []field{
		{key: KeyFlowRetentionDays, name: "flow_days",
			ptr: func(s *Settings) any { return &s.Retention.FlowDays },
			normalize: func(s *Settings) string {
				return checkRange(s.Retention.FlowDays, MinFlowRetentionDays, MaxFlowRetentionDays, "days")
			},
			// Earlier versions allowed longer retention. Keep as much data
			// as allowed rather than fall back to the much shorter default.
			repair: func(s *Settings) bool {
				if s.Retention.FlowDays > MaxFlowRetentionDays {
					s.Retention.FlowDays = MaxFlowRetentionDays
					return true
				}
				return false
			}},
		// After flow_days: it is checked against the flow retention.
		{key: KeyHourlyRetentionDays, name: "hourly_days",
			ptr: func(s *Settings) any { return &s.Retention.HourlyDays },
			normalize: func(s *Settings) string {
				if msg := checkRange(s.Retention.HourlyDays, MinHourlyRetentionDays, MaxHourlyRetentionDays, "days"); msg != "" {
					return msg
				}
				if s.Retention.HourlyDays < s.Retention.FlowDays {
					return fmt.Sprintf("Keep hourly totals at least as long as flow records (%s days).", formatInt(s.Retention.FlowDays))
				}
				return ""
			},
			repair: func(s *Settings) bool {
				if s.Retention.HourlyDays < s.Retention.FlowDays {
					s.Retention.HourlyDays = s.Retention.FlowDays
					return true
				}
				return false
			}},
	}
	collectionFields = []field{
		{key: KeyFlowListenAddrs, name: "listen_addrs",
			ptr: func(s *Settings) any { return &s.Collection.ListenAddrs },
			normalize: func(s *Settings) string {
				var msg string
				s.Collection.ListenAddrs, msg = NormalizeListenAddrs(s.Collection.ListenAddrs)
				return msg
			}},
		// After listen_addrs, so it is checked against the normalized
		// NetFlow and IPFIX addresses.
		{key: KeySFlowListenAddrs, name: "sflow_listen_addrs",
			ptr: func(s *Settings) any { return &s.Collection.SFlowListenAddrs },
			normalize: func(s *Settings) string {
				var msg string
				s.Collection.SFlowListenAddrs, msg = normalizeSFlowListenAddrs(s.Collection.SFlowListenAddrs, s.Collection.ListenAddrs)
				return msg
			},
			// A port saved in both lists stays a NetFlow and IPFIX port.
			repair: func(s *Settings) bool { return s.Collection.dropSFlowConflicts() }},
	}
	referenceDataFields = []field{
		{key: KeyGeoSource, name: "geo_source",
			ptr: func(s *Settings) any { return &s.ReferenceData.GeoSource },
			normalize: func(s *Settings) string {
				src := strings.TrimSpace(s.ReferenceData.GeoSource)
				if src == "" {
					src = GeoSourceDBIPLite
				}
				s.ReferenceData.GeoSource = src
				if !slices.ContainsFunc(GeoSources, func(g GeoSource) bool { return g.ID == src }) {
					return fmt.Sprintf("%q is not a supported source", src)
				}
				return ""
			}},
		// After geo_source: each is required by its source.
		{key: KeyMaxMindAccountID, name: "maxmind_account_id",
			ptr: func(s *Settings) any { return &s.ReferenceData.MaxMindAccountID },
			normalize: func(s *Settings) string {
				r := &s.ReferenceData
				r.MaxMindAccountID = strings.TrimSpace(r.MaxMindAccountID)
				switch {
				case r.MaxMindAccountID == "" && r.GeoSource == GeoSourceMaxMind:
					return "Enter your MaxMind account ID."
				case r.MaxMindAccountID != "" && (!isDigits(r.MaxMindAccountID) || len(r.MaxMindAccountID) > 20):
					return "The account ID is a number, shown on your MaxMind account page."
				}
				return ""
			}},
		{key: KeyMaxMindLicenseKey, name: "maxmind_license_key", secret: true,
			ptr: func(s *Settings) any { return &s.ReferenceData.MaxMindLicenseKey },
			normalize: func(s *Settings) string {
				r := &s.ReferenceData
				var msg string
				r.MaxMindLicenseKey, msg = normalizeCredential(r.MaxMindLicenseKey, "license key",
					r.GeoSource == GeoSourceMaxMind, "Enter your MaxMind license key.")
				return msg
			}},
		{key: KeyIPinfoToken, name: "ipinfo_token", secret: true,
			ptr: func(s *Settings) any { return &s.ReferenceData.IPinfoToken },
			normalize: func(s *Settings) string {
				r := &s.ReferenceData
				var msg string
				r.IPinfoToken, msg = normalizeCredential(r.IPinfoToken, "token",
					r.GeoSource == GeoSourceIPinfo, "Enter your IPinfo access token.")
				return msg
			}},
		{key: KeyIP2LocationToken, name: "ip2location_token", secret: true,
			ptr: func(s *Settings) any { return &s.ReferenceData.IP2LocationToken },
			normalize: func(s *Settings) string {
				r := &s.ReferenceData
				var msg string
				r.IP2LocationToken, msg = normalizeCredential(r.IP2LocationToken, "token",
					r.GeoSource == GeoSourceIP2Location, "Enter your IP2Location download token.")
				// IP2Location can't check a token without counting a
				// download, so its form is checked here.
				if msg == "" && strings.ContainsFunc(r.IP2LocationToken, func(c rune) bool {
					return c > unicode.MaxASCII || !unicode.IsLetter(c) && !unicode.IsDigit(c)
				}) {
					msg = "The download token has only letters and digits."
				}
				return msg
			}},
	}
	exportFields = []field{
		{key: KeyRawExportRowCap, name: "raw_row_cap",
			ptr: func(s *Settings) any { return &s.Export.RawRowCap },
			normalize: func(s *Settings) string {
				return checkRange(s.Export.RawRowCap, 1, MaxRawRowCap, "rows")
			}},
	}
	updatesFields = []field{
		{key: KeyCheckForUpdates, name: "check",
			ptr:       func(s *Settings) any { return &s.Updates.Check },
			normalize: func(*Settings) string { return "" }},
	}
	auditFields = []field{
		{key: KeyAuditRetentionDays, name: "retention_days",
			ptr: func(s *Settings) any { return &s.Audit.RetentionDays },
			normalize: func(s *Settings) string {
				return checkRange(s.Audit.RetentionDays, audit.MinRetentionDays, audit.MaxRetentionDays, "days")
			}},
	}
	allFields = slices.Concat(organizationFields, retentionFields, collectionFields, referenceDataFields,
		exportFields, updatesFields, auditFields)
)

// normalizeFields normalizes the given fields of s and returns a
// ValidationError if any is invalid.
func normalizeFields(s *Settings, fields []field) error {
	var errs map[string]string
	for _, f := range fields {
		if msg := f.normalize(s); msg != "" {
			if errs == nil {
				errs = map[string]string{}
			}
			errs[f.name] = msg
		}
	}
	if errs != nil {
		return &ValidationError{Fields: errs}
	}
	return nil
}

// normalizeCredential checks a license key or token, which is required if
// needed is true.
func normalizeCredential(v, what string, needed bool, missing string) (string, string) {
	v = strings.TrimSpace(v)
	switch {
	case v == "" && needed:
		return v, missing
	case len(v) > MaxCredentialLength:
		return v, fmt.Sprintf("The %s is too long.", what)
	case strings.ContainsFunc(v, func(r rune) bool { return r > unicode.MaxASCII || !unicode.IsPrint(r) || unicode.IsSpace(r) }):
		return v, fmt.Sprintf("The %s can't contain spaces or special characters.", what)
	}
	return v, ""
}

func normalizeName(name string) (string, string) {
	name = strings.TrimSpace(name)
	switch {
	case !utf8.ValidString(name):
		return name, "The name is not valid text."
	case utf8.RuneCountInString(name) > MaxOrganizationName:
		return name, fmt.Sprintf("Use at most %d characters.", MaxOrganizationName)
	case strings.ContainsFunc(name, unicode.IsControl):
		return name, "The name can't contain control characters."
	}
	return name, ""
}

func normalizeTimeZone(tz string) (string, string) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return "", ""
	}
	// "Local" means the server's zone, which is not a stable choice.
	if tz == "Local" || strings.Contains(tz, "..") {
		return tz, fmt.Sprintf("%q is not a known time zone.", tz)
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return tz, fmt.Sprintf("%q is not a known time zone.", tz)
	}
	return tz, ""
}

func checkRange(v, lo, hi int, unit string) string {
	if v < lo || v > hi {
		return fmt.Sprintf("Enter a number of %s from %s to %s.", unit, formatInt(lo), formatInt(hi))
	}
	return ""
}

// formatInt formats n with thousands separators.
func formatInt(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// NormalizeListenAddrs checks a list of flow listener addresses and returns
// them in canonical form. Each entry is a UDP port ("2055"), which listens
// on every address, or a host:port pair with an IP address
// ("192.0.2.1:2055", "[2001:db8::1]:4739"). On failure it returns a message
// for the user.
func NormalizeListenAddrs(addrs []string) ([]string, string) {
	if len(addrs) == 0 {
		return addrs, "Add at least one port."
	}
	if len(addrs) > MaxListenAddrs {
		return addrs, fmt.Sprintf("Use at most %d addresses.", MaxListenAddrs)
	}
	out := make([]string, 0, len(addrs))
	type parsed struct {
		host netip.Addr // invalid for every address
		port uint16
	}
	var seen []parsed
	for _, raw := range addrs {
		addr, host, port, msg := normalizeListenAddr(raw)
		if msg != "" {
			return addrs, msg
		}
		for _, p := range seen {
			// The same port on every address and on one address conflict.
			if p.port == port && (!p.host.IsValid() || !host.IsValid() || p.host == host) {
				return addrs, fmt.Sprintf("Port %d is listed more than once.", port)
			}
		}
		seen = append(seen, parsed{host: host, port: port})
		out = append(out, addr)
	}
	return out, ""
}

// normalizeSFlowListenAddrs checks the sFlow listen addresses like
// NormalizeListenAddrs, except that the list may be empty, and checks that
// none of them uses a port of the NetFlow and IPFIX addresses in other.
func normalizeSFlowListenAddrs(addrs, other []string) ([]string, string) {
	if len(addrs) == 0 {
		return []string{}, ""
	}
	out, msg := NormalizeListenAddrs(addrs)
	if msg != "" {
		return addrs, msg
	}
	for _, a := range out {
		if port, ok := conflictingPort(a, other); ok {
			return addrs, fmt.Sprintf("Port %d is already a NetFlow and IPFIX port. Every port accepts sFlow too, so list it once.", port)
		}
	}
	return out, ""
}

// conflictingPort reports whether the listen address addr uses the same
// port as one of others, on every address or on the same address, and
// returns the port. Addresses that don't parse are ignored.
func conflictingPort(addr string, others []string) (uint16, bool) {
	_, host, port, msg := normalizeListenAddr(addr)
	if msg != "" {
		return 0, false
	}
	for _, o := range others {
		_, oHost, oPort, msg := normalizeListenAddr(o)
		if msg == "" && oPort == port && (!host.IsValid() || !oHost.IsValid() || host == oHost) {
			return port, true
		}
	}
	return 0, false
}

// dropSFlowConflicts removes the sFlow listen addresses whose port is also
// a NetFlow and IPFIX port, and reports whether it removed any. It repairs
// saved settings: an earlier version had only one list, and a port moved
// into it while the other list kept the default would otherwise conflict.
func (c *Collection) dropSFlowConflicts() bool {
	n := len(c.SFlowListenAddrs)
	c.SFlowListenAddrs = slices.DeleteFunc(slices.Clone(c.SFlowListenAddrs), func(a string) bool {
		_, conflict := conflictingPort(a, c.ListenAddrs)
		return conflict
	})
	return len(c.SFlowListenAddrs) != n
}

func normalizeListenAddr(raw string) (addr string, host netip.Addr, port uint16, msg string) {
	s := strings.TrimSpace(raw)
	hostPart, portPart := "", s
	if !isDigits(s) {
		var err error
		hostPart, portPart, err = net.SplitHostPort(s)
		if err != nil {
			return "", host, 0, fmt.Sprintf("%q is not a port or an address:port pair.", raw)
		}
	}
	n, err := strconv.ParseUint(portPart, 10, 16)
	if err != nil || n == 0 || !isDigits(portPart) {
		return "", host, 0, fmt.Sprintf("%q: the port must be a number from 1 to 65535.", raw)
	}
	port = uint16(n)
	if hostPart != "" {
		host, err = netip.ParseAddr(hostPart)
		if err != nil || host.Zone() != "" {
			return "", host, 0, fmt.Sprintf("%q: use an IP address, not a host name.", raw)
		}
		host = host.Unmap()
		if host.IsUnspecified() {
			// 0.0.0.0 and :: listen on every address, like no host.
			host = netip.Addr{}
		}
	}
	if !host.IsValid() {
		return ":" + strconv.Itoa(int(port)), host, port, ""
	}
	return netip.AddrPortFrom(host, port).String(), host, port, ""
}

func isDigits(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
}
