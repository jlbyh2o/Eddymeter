package refdata

import (
	"context"
	"errors"
	"slices"
	"time"
)

// AS and country data sources.
const (
	// SourceDBIPLite is DB-IP's free Lite databases, which need no account.
	// They are licensed under CC BY 4.0 and updated monthly.
	SourceDBIPLite = "dbip-lite"
	// SourceMaxMind is MaxMind's free GeoLite databases, which need a
	// MaxMind account ID and license key. They are licensed under the
	// GeoLite End User License Agreement and updated twice a week.
	SourceMaxMind = "maxmind-geolite"
	// SourceIPinfo is IPinfo's free Lite database, which needs an IPinfo
	// access token. It is licensed under CC BY-SA 4.0 and updated daily.
	SourceIPinfo = "ipinfo-lite"
	// SourceIP2Location is IP2Location's free LITE databases, which need
	// an IP2Location download token. They are licensed under CC BY-SA 4.0
	// and updated on the 1st and 15th of each month.
	SourceIP2Location = "ip2location-lite"
)

// DefaultSource is the source used when none is configured.
const DefaultSource = SourceDBIPLite

// GeoConfig selects the AS and country data source and holds the
// credentials it needs.
type GeoConfig struct {
	// Source is one of SourceDBIPLite, SourceMaxMind, SourceIPinfo, or
	// SourceIP2Location. An empty or unknown source means DefaultSource.
	Source string
	// MaxMindAccountID and MaxMindLicenseKey authenticate MaxMind
	// downloads.
	MaxMindAccountID  string
	MaxMindLicenseKey string
	// IPinfoToken authenticates IPinfo downloads.
	IPinfoToken string
	// IP2LocationToken authenticates IP2Location downloads.
	IP2LocationToken string
}

// SourceInfo describes an AS and country data source.
type SourceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Sources lists the supported AS and country data sources, the default
// first.
func Sources() []SourceInfo {
	out := make([]SourceInfo, len(geoSources))
	for i, src := range geoSources {
		out[i] = SourceInfo{ID: src.id, Name: src.name}
	}
	return out
}

// geoFile describes one database file of a source.
type geoFile struct {
	// prefix names the stored file: <prefix>-<version>.mmdb.
	prefix string
	// remote names the file at the source: the base name of a DB-IP
	// download, a MaxMind edition ID, or an IP2Location download code.
	remote  string
	format  recordFormat
	content geoContent
}

// datasets returns the names of the datasets the file provides.
func (f geoFile) datasets() []string {
	var out []string
	if f.content.asn {
		out = append(out, DatasetASN)
	}
	if f.content.country {
		out = append(out, DatasetCountry)
	}
	return out
}

// fetchFunc downloads and opens the newest release of a file if it is newer
// than the loaded version, which is "" when the file is not loaded. It
// returns errUpToDate if the loaded release is still the newest.
type fetchFunc func(ctx context.Context, m *Manager, cfg GeoConfig, f geoFile, loaded string) (*geoDB, []byte, error)

// geoSource describes an AS and country data source.
type geoSource struct {
	id, name string
	// versionLayout is the time layout of release versions, which sort in
	// release order.
	versionLayout string
	files         []geoFile
	// current, if set, reports whether a loaded version is the newest one
	// there can be, so no check is needed.
	current func(now time.Time, loaded string) bool
	// released, if set, returns when the newest release that can be out
	// at a time became available. Each file is then checked once per
	// release, and failures are retried no sooner than retryStale: for a
	// source whose every check is a download, with few allowed.
	released func(now time.Time) time.Time
	// refresh is how long after a successful check the next one is due.
	refresh time.Duration
	fetch   fetchFunc
	// test checks the credentials in cfg without downloading data.
	test func(ctx context.Context, m *Manager, cfg GeoConfig) error
}

// errUpToDate means the loaded release is still the newest one.
var errUpToDate = errors.New("up to date")

// ErrRejected matches errors caused by credentials that a source refused
// or that are missing, as opposed to failures to reach the source.
var ErrRejected = errors.New("credentials rejected")

// geoSources lists the sources, the default first.
var geoSources = []*geoSource{
	{
		id: SourceDBIPLite, name: "DB-IP Lite", versionLayout: monthLayout,
		files: []geoFile{
			{prefix: "dbip-asn-lite", remote: "dbip-asn-lite", format: formatMaxMind, content: geoContent{asn: true}},
			{prefix: "dbip-country-lite", remote: "dbip-country-lite", format: formatMaxMind, content: geoContent{country: true}},
		},
		// DB-IP publishes a new release at the start of each month.
		current: func(now time.Time, loaded string) bool { return loaded >= now.UTC().Format(monthLayout) },
		refresh: retryStale,
		fetch:   fetchDBIP,
		test:    func(context.Context, *Manager, GeoConfig) error { return nil },
	},
	{
		id: SourceMaxMind, name: "MaxMind GeoLite", versionLayout: time.DateOnly,
		files: []geoFile{
			{prefix: "geolite2-asn", remote: "GeoLite2-ASN", format: formatMaxMind, content: geoContent{asn: true}},
			{prefix: "geolite2-country", remote: "GeoLite2-Country", format: formatMaxMind, content: geoContent{country: true}},
		},
		// Checking costs a HEAD request, which doesn't count against the
		// account's daily download limit; MaxMind publishes twice a week.
		refresh: 24 * time.Hour,
		fetch:   fetchMaxMind,
		test:    testMaxMind,
	},
	{
		id: SourceIPinfo, name: "IPinfo Lite", versionLayout: time.DateOnly,
		files: []geoFile{
			{prefix: "ipinfo-lite", format: formatIPinfo, content: geoContent{asn: true, country: true}},
		},
		// IPinfo publishes daily, but the only way to check is to download
		// the whole file, so it is refreshed weekly.
		refresh: 7 * 24 * time.Hour,
		fetch:   fetchIPinfo,
		test:    testIPinfo,
	},
	{
		id: SourceIP2Location, name: "IP2Location LITE", versionLayout: time.DateOnly,
		files: []geoFile{
			{prefix: "ip2location-lite-asn", remote: "DBASNLITEMMDB", format: formatMaxMind, content: geoContent{asn: true}},
			{prefix: "ip2location-lite-db1", remote: "DB1LITEMMDB", format: formatMaxMind, content: geoContent{country: true}},
		},
		// IP2Location publishes on the 1st and 15th, asks for few
		// downloads, and checking means downloading: each file is
		// downloaded once per release.
		released: ip2locationReleased,
		refresh:  retryStale,
		fetch:    fetchIP2Location,
		test:     testIP2Location,
	},
}

// sourceByID returns the source with the given ID, or the default source.
func sourceByID(id string) *geoSource {
	if i := slices.IndexFunc(geoSources, func(s *geoSource) bool { return s.id == id }); i >= 0 {
		return geoSources[i]
	}
	return geoSources[0]
}

// SourceName returns the display name of a source, such as "DB-IP Lite".
// An unknown ID gets the default source's name.
func SourceName(id string) string {
	return sourceByID(id).name
}

// TestCredentials checks that the source in cfg accepts its credentials,
// without downloading or changing any data. DB-IP Lite needs none, so it
// always passes. IP2Location counts every request as a download, so only
// whether its token is set is checked. A refused or missing credential returns an error matching
// ErrRejected; a failure to reach the source returns another error. Errors
// are meant for the user and never contain the credentials.
func (m *Manager) TestCredentials(ctx context.Context, cfg GeoConfig) error {
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	return sourceByID(cfg.Source).test(ctx, m, cfg)
}
