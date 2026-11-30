// Package refdata provides the reference data Flowalyzer uses to describe
// addresses and ports: AS numbers and countries from DB-IP Lite, and service
// and protocol names from the IANA registries (see package iana).
//
// A Manager loads the data from its data directory at startup and keeps it
// up to date in the background. Internet access is optional: when a download
// fails, the previously loaded data stays in use, and lookups in data that
// was never loaded return "unknown". Lookups are safe for concurrent use and
// never block on an update; a refreshed database replaces the old one
// atomically.
//
// DB-IP Lite data is licensed under CC BY 4.0 and requires an attribution
// link to https://db-ip.com wherever results are shown.
package refdata

import (
	"cmp"
	"context"
	"iter"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
	"github.com/jlbyh2o/Flowalyzer/internal/version"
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
	// DBIPURL is the base URL of DB-IP's downloads; it defaults to
	// DefaultDBIPURL.
	DBIPURL string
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

	mu     sync.Mutex
	status map[string]*Status
}

// datasetInfo describes the datasets, in display order.
var datasetInfo = []Status{
	{Name: DatasetASN, Description: "AS numbers and names", Source: "DB-IP Lite"},
	{Name: DatasetCountry, Description: "Countries", Source: "DB-IP Lite"},
	{Name: DatasetIANA, Description: "Service and protocol names", Source: "IANA"},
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
		userAgent: "Flowalyzer/" + version.Version + " (+https://github.com/jlbyh2o/Flowalyzer)",
		status:    make(map[string]*Status, len(datasetInfo)),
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
	return m
}

// Load restores stored status and loads previously downloaded data from the
// data directory. Missing or unreadable files are not an error: the data is
// downloaded again by Run.
func (m *Manager) Load(ctx context.Context) {
	if m.opts.Store != nil {
		stored, err := m.opts.Store.LoadStatus(ctx)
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

	for _, ds := range dbipDatasets {
		m.loadDBIPFile(ds)
	}
	m.loadIANAFiles()
}

// Run checks for updates now and then periodically until ctx is canceled.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	for {
		m.CheckNow(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// CheckNow downloads any dataset that is due for an update. Run calls it
// periodically.
func (m *Manager) CheckNow(ctx context.Context) {
	for _, ds := range dbipDatasets {
		if ctx.Err() != nil {
			return
		}
		if m.dbipDue(ds) {
			m.refreshDBIP(ctx, ds)
		}
	}
	if ctx.Err() == nil && m.ianaDue() {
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

// LookupASName returns the AS numbers whose organization name equals name,
// ignoring letter case, in ascending order.
func (m *Manager) LookupASName(name string) []uint32 {
	return m.matchAS(func(org string) bool { return strings.EqualFold(org, name) })
}

// SearchAS returns up to limit ASes whose organization name contains query,
// ignoring letter case, ordered by AS number. It is meant for autocomplete
// and "contains" filters.
func (m *Manager) SearchAS(query string, limit int) []AS {
	query = strings.ToLower(query)
	numbers := m.matchAS(func(org string) bool { return strings.Contains(strings.ToLower(org), query) })
	if limit > 0 && len(numbers) > limit {
		numbers = numbers[:limit]
	}
	out := make([]AS, len(numbers))
	for i, n := range numbers {
		out[i] = AS{Number: n, Name: m.ASName(n)}
	}
	return out
}

func (m *Manager) matchAS(match func(org string) bool) []uint32 {
	var out []uint32
	for n, org := range m.ASNames() {
		if match(org) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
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
