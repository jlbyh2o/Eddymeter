// Package refdata provides the reference data Eddymeter uses to describe
// addresses and ports: AS numbers and countries from DB-IP Lite, MaxMind
// GeoLite, IPinfo Lite, or IP2Location LITE, and service and protocol names from the IANA
// registries (see package iana).
//
// A Manager loads the data from its data directory at startup and keeps it
// up to date in the background. Internet access is optional: when a download
// fails, the previously loaded data stays in use, and lookups in data that
// was never loaded return "unknown". Lookups are safe for concurrent use and
// never block on an update; a refreshed database replaces the old one
// atomically.
//
// Each AS and country source requires attribution wherever results are
// shown: DB-IP Lite (CC BY 4.0) a link to https://db-ip.com, MaxMind
// GeoLite (GeoLite End User License Agreement, CC BY-SA 4.0) a credit to
// MaxMind with a link to https://www.maxmind.com, IPinfo Lite
// (CC BY-SA 4.0) a link to https://ipinfo.io, and IP2Location LITE
// (CC BY-SA 4.0) a credit for each database with a link to
// https://www.ip2location.com.
package refdata

import (
	"cmp"
	"context"
	"iter"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/refdata/iana"
	"github.com/jlbyh2o/Eddymeter/internal/version"
)

// DefaultDBIPURL is where DB-IP publishes its free Lite databases.
const DefaultDBIPURL = "https://download.db-ip.com/free"

// Update timing.
const (
	// checkInterval is how often the background loop looks for due updates.
	checkInterval = 10 * time.Minute
	// retryMissing is the wait after a failed download when no data is
	// loaded, for example on a server without internet access.
	retryMissing = time.Hour
	// retryStale is the wait between checks when older data is loaded but
	// a newer release is due, for example early in the month before DB-IP
	// publishes, or after a failed download.
	retryStale = 6 * time.Hour
	// ianaRefresh is how often the IANA registries are downloaded again.
	ianaRefresh = 30 * 24 * time.Hour
	// downloadTimeout bounds one dataset download.
	downloadTimeout = 5 * time.Minute
	// testTimeout bounds a request that checks credentials or a release
	// date.
	testTimeout = 30 * time.Second
	// storeTimeout bounds saving a status to the StatusStore.
	storeTimeout = 5 * time.Second
)

// Options configures a Manager.
type Options struct {
	// DataDir is the directory downloaded data is stored in. It is created
	// if needed.
	DataDir string
	// Store persists dataset status. It may be nil.
	Store StatusStore
	// Logger receives update messages. It defaults to slog.Default().
	Logger *slog.Logger
	// Client makes download requests. It defaults to a client with
	// download timeouts.
	Client *http.Client
	// Geo selects the AS and country data source. It can be changed later
	// with SetGeoConfig.
	Geo GeoConfig
	// DBIPURL is the base URL of DB-IP's downloads; it defaults to
	// DefaultDBIPURL.
	DBIPURL string
	// MaxMindURL is the base URL of MaxMind's downloads; it defaults to
	// DefaultMaxMindURL.
	MaxMindURL string
	// IPinfoURL is the URL of the IPinfo Lite database; it defaults to
	// DefaultIPinfoURL.
	IPinfoURL string
	// IP2LocationURL is the URL of IP2Location's downloads; it defaults
	// to DefaultIP2LocationURL.
	IP2LocationURL string
	// IANAServicesURL and IANAProtocolsURL default to the IANA registry
	// URLs in package iana.
	IANAServicesURL  string
	IANAProtocolsURL string
	// Now returns the current time; it defaults to time.Now. For tests.
	Now func() time.Time
}

// Manager loads, refreshes, and answers lookups in reference data.
type Manager struct {
	opts      Options
	logger    *slog.Logger
	userAgent string

	asn     atomic.Pointer[geoDB]
	country atomic.Pointer[geoDB]
	iana    atomic.Pointer[iana.Registry]

	// geoMu guards geo, the configured AS and country source, and
	// geoChanged, set when it changes until the next check.
	geoMu      sync.Mutex
	geo        GeoConfig
	geoChanged bool

	// checkReq wakes Run to check for updates now; see RequestCheck.
	checkReq chan struct{}
	// checkMu guards checkPending, set from RequestCheck until Run starts
	// the requested check, wakePending, set likewise when Run is woken for
	// a check of what is due only, and checkRunning, set while Run checks.
	checkMu      sync.Mutex
	checkPending bool
	wakePending  bool
	checkRunning bool

	// asnChanged is closed and replaced when a new AS database is
	// installed; asnMu guards it.
	asnMu      sync.Mutex
	asnChanged chan struct{}

	mu     sync.Mutex
	status map[string]*Status
	// checked records which files this process has tried to download, by
	// stored file prefix.
	checked map[string]bool
	// staged holds files of the configured source that downloaded during
	// a switch that couldn't finish, by stored file prefix, until it can.
	staged map[string]fetched
}

// datasetInfo describes the datasets, in display order.
var datasetInfo = []Status{
	{Name: DatasetASN, Description: "AS numbers and names"},
	{Name: DatasetCountry, Description: "Countries"},
	{Name: DatasetIANA, Description: "Service and protocol names", Source: "IANA", SourceID: "iana"},
}

// New returns a Manager with the built-in IANA registries loaded. Call Load
// to load downloaded data from disk, then Run to keep it up to date.
func New(opts Options) *Manager {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: downloadTimeout}
	}
	if opts.DBIPURL == "" {
		opts.DBIPURL = DefaultDBIPURL
	}
	opts.DBIPURL = strings.TrimSuffix(opts.DBIPURL, "/")
	if opts.MaxMindURL == "" {
		opts.MaxMindURL = DefaultMaxMindURL
	}
	opts.MaxMindURL = strings.TrimSuffix(opts.MaxMindURL, "/")
	if opts.IPinfoURL == "" {
		opts.IPinfoURL = DefaultIPinfoURL
	}
	if opts.IP2LocationURL == "" {
		opts.IP2LocationURL = DefaultIP2LocationURL
	}
	if opts.IANAServicesURL == "" {
		opts.IANAServicesURL = iana.ServicesURL
	}
	if opts.IANAProtocolsURL == "" {
		opts.IANAProtocolsURL = iana.ProtocolsURL
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	m := &Manager{
		opts:      opts,
		logger:    opts.Logger.With(slog.String("component", "refdata")),
		userAgent: "Eddymeter/" + version.Version + " (+https://github.com/jlbyh2o/Eddymeter)",
		status:    make(map[string]*Status, len(datasetInfo)),
		checked:   make(map[string]bool, len(datasetInfo)),
		staged:    make(map[string]fetched),
		checkReq:  make(chan struct{}, 1),
		geo:       opts.Geo.selected(),

		asnChanged: make(chan struct{}),
	}
	for _, info := range datasetInfo {
		st := info
		st.State = StatePending
		m.status[info.Name] = &st
	}

	builtin := iana.Embedded()
	m.iana.Store(builtin)
	ianaStatus := m.status[DatasetIANA]
	ianaStatus.Loaded = true
	ianaStatus.Version = builtin.Version()
	m.labelUnloaded()
	return m
}

// Load restores stored status and loads previously downloaded data from the
// data directory. Missing or unreadable files are not an error: the data is
// downloaded again by Run.
func (m *Manager) Load(ctx context.Context) {
	if m.opts.Store != nil {
		loadCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		stored, err := m.opts.Store.LoadStatus(loadCtx)
		cancel()
		if err != nil {
			m.logger.Warn("could not load reference data status", slog.Any("error", err))
		}
		m.mu.Lock()
		for _, s := range stored {
			if st, ok := m.status[s.Name]; ok {
				st.State, st.Message = s.State, s.Message
				st.UpdatedAt, st.CheckedAt = s.UpdatedAt, s.CheckedAt
			}
		}
		m.mu.Unlock()
	}

	removeTempFiles(m.opts.DataDir)
	removeTempFiles(filepath.Join(m.opts.DataDir, ianaDir))
	m.loadGeoFiles()
	m.loadIANAFiles()
}

// Run checks for updates now and then periodically until ctx is canceled.
// It also checks whenever RequestCheck is called.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	woken := false
	for {
		m.checkMu.Lock()
		m.checkRunning = true
		force := false
		if woken {
			force = m.checkPending
			m.checkPending, m.wakePending = false, false
		}
		m.checkMu.Unlock()

		m.check(ctx, force)

		m.checkMu.Lock()
		m.checkRunning = false
		m.checkMu.Unlock()

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			woken = false
		case <-m.checkReq:
			woken = true
		}
	}
}

// CheckNow downloads any dataset that is due for an update. Run calls it
// periodically.
func (m *Manager) CheckNow(ctx context.Context) {
	m.check(ctx, false)
}

// RequestCheck asks Run to look for newer data for every dataset now, even
// if none is due, for example after the server's internet access was fixed.
// If a check is under way, another one follows it. RequestCheck returns at
// once; Checking reports when the check is done.
func (m *Manager) RequestCheck() {
	m.wake(true)
}

// wake asks Run to check now: with force, for newer data for every
// dataset, otherwise only for what is due.
func (m *Manager) wake(force bool) {
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	if force {
		if m.checkPending {
			return
		}
		m.checkPending = true
	} else {
		if m.checkPending || m.wakePending {
			return
		}
		m.wakePending = true
	}
	select {
	case m.checkReq <- struct{}{}:
	default:
	}
}

// Checking reports whether an update check is under way or requested.
func (m *Manager) Checking() bool {
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	return m.checkPending || m.wakePending || m.checkRunning
}

// check downloads the datasets that are due for an update, or with force,
// looks for newer data for every dataset.
func (m *Manager) check(ctx context.Context, force bool) {
	m.refreshGeo(ctx, force)
	if ctx.Err() == nil && (force || m.ianaDue()) {
		m.refreshIANA(ctx)
	}
}

// Status returns the status of every dataset, in display order.
func (m *Manager) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(datasetInfo))
	for _, info := range datasetInfo {
		out = append(out, *m.status[info.Name])
	}
	return out
}

// updateStatus changes a dataset's status under the lock and saves it.
func (m *Manager) updateStatus(ctx context.Context, name string, update func(*Status)) {
	m.mu.Lock()
	st := m.status[name]
	update(st)
	snapshot := *st
	m.mu.Unlock()

	if m.opts.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := m.opts.Store.SaveStatus(ctx, snapshot); err != nil {
		m.logger.Warn("could not save reference data status", slog.String("dataset", name), slog.Any("error", err))
	}
}

func (m *Manager) statusOf(name string) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *m.status[name]
}

func (m *Manager) checkedSinceStart(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checked[name]
}

// LookupAS returns the AS number that announces addr, or 0 if it is
// unknown, private, or the AS database is not loaded.
func (m *Manager) LookupAS(addr netip.Addr) uint32 {
	db := m.asn.Load()
	if db == nil {
		return 0
	}
	return db.lookupAS(addr)
}

// LookupCountry returns the ISO 3166-1 alpha-2 country code of addr, or ""
// if it is unknown, private, or the country database is not loaded.
func (m *Manager) LookupCountry(addr netip.Addr) string {
	db := m.country.Load()
	if db == nil {
		return ""
	}
	return db.lookupCountry(addr)
}

// AS is an autonomous system number and its organization name.
type AS struct {
	Number uint32
	Name   string
}

// ASName returns the organization name of an AS number, or "".
func (m *Manager) ASName(number uint32) string {
	db := m.asn.Load()
	if db == nil {
		return ""
	}
	return db.asNames[number]
}

// ASNames returns every known AS number and organization name, in no
// particular order. It is empty when the AS database is not loaded.
func (m *Manager) ASNames() iter.Seq2[uint32, string] {
	db := m.asn.Load()
	if db == nil {
		return func(func(uint32, string) bool) {}
	}
	return maps.All(db.asNames)
}

// ASNamesChanged returns a channel that is closed when a new AS database
// replaces the AS names, such as after the monthly download. Get the channel
// before reading ASNames, so a change in between isn't missed.
func (m *Manager) ASNamesChanged() <-chan struct{} {
	m.asnMu.Lock()
	defer m.asnMu.Unlock()
	return m.asnChanged
}

// LookupASName returns the AS numbers whose organization name equals name,
// ignoring letter case, in ascending order.
func (m *Manager) LookupASName(name string) []uint32 {
	var out []uint32
	for _, as := range m.matchAS(func(org string) bool { return strings.EqualFold(org, name) }) {
		out = append(out, as.Number)
	}
	return out
}

// SearchAS returns up to limit ASes (all if limit <= 0) whose organization
// name contains query, ignoring letter case, ordered by AS number. It is
// meant for autocomplete and "contains" filters.
func (m *Manager) SearchAS(query string, limit int) []AS {
	query = strings.ToLower(query)
	out := m.matchAS(func(org string) bool { return strings.Contains(strings.ToLower(org), query) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// matchAS returns the ASes whose name matches, ordered by AS number, all
// from the same database even if it is replaced meanwhile.
func (m *Manager) matchAS(match func(org string) bool) []AS {
	db := m.asn.Load()
	if db == nil {
		return nil
	}
	var out []AS
	for n, org := range db.asNames {
		if match(org) {
			out = append(out, AS{Number: n, Name: org})
		}
	}
	slices.SortFunc(out, func(a, b AS) int { return cmp.Compare(a.Number, b.Number) })
	return out
}

// CountryName returns the English name of an ISO country code, or "".
func (m *Manager) CountryName(code string) string {
	db := m.country.Load()
	if db == nil {
		return ""
	}
	return db.countryNames[strings.ToUpper(code)]
}

// LookupCountryName returns the ISO code of a country given its English name
// or its code, ignoring letter case.
func (m *Manager) LookupCountryName(name string) (string, bool) {
	db := m.country.Load()
	if db == nil {
		return "", false
	}
	name = strings.TrimSpace(name)
	if _, ok := db.countryNames[strings.ToUpper(name)]; ok {
		return strings.ToUpper(name), true
	}
	codes := slices.SortedFunc(maps.Keys(db.countryNames), cmp.Compare)
	for _, code := range codes {
		if strings.EqualFold(db.countryNames[code], name) {
			return code, true
		}
	}
	return "", false
}

// IANA returns the current service and protocol name registry. It is never
// nil: the built-in snapshot is used until a newer one is downloaded.
func (m *Manager) IANA() *iana.Registry {
	return m.iana.Load()
}
