package refdata

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

// fakeServer serves DB-IP and IANA files from a map and counts requests.
type fakeServer struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	files    map[string][]byte // path → body; missing paths get 404
	modified time.Time         // Last-Modified of the IANA files
	requests []string
}

const (
	ianaServicesCSV  = "Service Name,Port Number,Transport Protocol\nhttps,443,tcp\nmyservice,4242,udp\n"
	ianaProtocolsCSV = "Decimal,Keyword,Protocol\n6,TCP,Transmission Control\n17,UDP,User Datagram\n"
)

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	f := &fakeServer{
		t:        t,
		files:    map[string][]byte{},
		modified: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	f.files["/iana/services.csv"] = []byte(ianaServicesCSV)
	f.files["/iana/protocols.csv"] = []byte(ianaProtocolsCSV)
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.URL.Path)
	if !strings.HasPrefix(r.Header.Get("User-Agent"), "Flowalyzer/") {
		f.t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
	}
	body, ok := f.files[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/iana/") {
		w.Header().Set("Last-Modified", f.modified.Format(http.TimeFormat))
	}
	_, _ = w.Write(body)
}

// publish makes a DB-IP release available for download.
func (f *fakeServer) publish(month string, asData, countryData []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if asData != nil {
		f.files["/dbip/dbip-asn-lite-"+month+".mmdb.gz"] = gzipBytes(f.t, asData)
	}
	if countryData != nil {
		f.files["/dbip/dbip-country-lite-"+month+".mmdb.gz"] = gzipBytes(f.t, countryData)
	}
}

func (f *fakeServer) set(path string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = body
}

// takeRequests returns and clears the request log.
func (f *fakeServer) takeRequests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.requests
	f.requests = nil
	return r
}

// clock is a settable time source.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// memStore is an in-memory StatusStore.
type memStore struct {
	mu   sync.Mutex
	rows map[string]Status
}

func (s *memStore) LoadStatus(context.Context) ([]Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Status
	for _, st := range s.rows {
		out = append(out, st)
	}
	return out, nil
}

func (s *memStore) SaveStatus(_ context.Context, st Status) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows == nil {
		s.rows = map[string]Status{}
	}
	s.rows[st.Name] = st
	return nil
}

type fixture struct {
	srv   *fakeServer
	clock *clock
	dir   string
	store *memStore
	// statusStore, if set, replaces store in geoManager.
	statusStore StatusStore
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{
		srv:   newFakeServer(t),
		clock: &clock{now: time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)},
		dir:   t.TempDir(),
		store: &memStore{},
	}
}

func (f *fixture) manager(t *testing.T) *Manager {
	t.Helper()
	m := New(Options{
		DataDir:          f.dir,
		Store:            f.store,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		Client:           f.srv.srv.Client(),
		DBIPURL:          f.srv.srv.URL + "/dbip/",
		IANAServicesURL:  f.srv.srv.URL + "/iana/services.csv",
		IANAProtocolsURL: f.srv.srv.URL + "/iana/protocols.csv",
		Now:              f.clock.Now,
	})
	m.Load(context.Background())
	return m
}

func statusOf(t *testing.T, m *Manager, name string) Status {
	t.Helper()
	for _, st := range m.Status() {
		if st.Name == name {
			return st
		}
	}
	t.Fatalf("no status for %s", name)
	return Status{}
}

func storedFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

var (
	cloudflare = netip.MustParseAddr("1.1.1.1")
	google6    = netip.MustParseAddr("2001:4860:4860::8888")
)

func TestDownloadSuccess(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	m := f.manager(t)

	// Nothing is loaded before the first check.
	if m.LookupAS(cloudflare) != 0 || m.LookupCountry(cloudflare) != "" {
		t.Fatal("lookups returned data before any download")
	}
	if st := statusOf(t, m, DatasetASN); st.Loaded || st.State != StatePending {
		t.Fatalf("initial status = %+v", st)
	}

	m.CheckNow(context.Background())

	if got := m.LookupAS(cloudflare); got != 13335 {
		t.Errorf("LookupAS = %d", got)
	}
	if got := m.LookupCountry(google6); got != "US" {
		t.Errorf("LookupCountry = %q", got)
	}
	for _, name := range []string{DatasetASN, DatasetCountry} {
		st := statusOf(t, m, name)
		if !st.Loaded || st.State != StateOK || st.Version != "2026-11" || st.Message != "" ||
			!st.UpdatedAt.Equal(f.clock.Now()) || !st.CheckedAt.Equal(f.clock.Now()) {
			t.Errorf("status = %+v", st)
		}
		if stored := f.store.rows[name]; stored.Version != "2026-11" || stored.State != StateOK {
			t.Errorf("stored status = %+v", stored)
		}
	}

	// The newer IANA download replaced the built-in registry and was stored.
	if got := m.IANA().ServiceName(iana.ProtocolUDP, 4242); got != "MYSERVICE" {
		t.Errorf("IANA service = %q", got)
	}
	if st := statusOf(t, m, DatasetIANA); st.Version != "2099-01-01" || st.State != StateOK || !st.Loaded {
		t.Errorf("IANA status = %+v", st)
	}

	if got := storedFiles(t, f.dir); !slices.Equal(got, []string{"dbip-asn-lite-2026-11.mmdb", "dbip-country-lite-2026-11.mmdb", "iana"}) {
		t.Errorf("stored files = %v", got)
	}

	// Everything is current, so another check makes no requests.
	f.srv.takeRequests()
	f.clock.Advance(7 * time.Hour)
	m.CheckNow(context.Background())
	if r := f.srv.takeRequests(); len(r) != 0 {
		t.Errorf("second check made requests: %v", r)
	}
}

func TestNameLookups(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	m := f.manager(t)

	// Before anything is loaded, name lookups are empty.
	if m.ASName(13335) != "" || m.LookupASName("Google LLC") != nil || m.CountryName("US") != "" {
		t.Error("name lookups returned data before any download")
	}
	if _, ok := m.LookupCountryName("Ireland"); ok {
		t.Error("LookupCountryName succeeded before any download")
	}

	changed := m.ASNamesChanged()
	m.CheckNow(context.Background())
	select {
	case <-changed:
	default:
		t.Error("installing the AS database did not close ASNamesChanged")
	}
	if next := m.ASNamesChanged(); next == changed {
		t.Error("ASNamesChanged returned the closed channel again")
	}

	if got := m.ASName(13335); got != "Cloudflare, Inc." {
		t.Errorf("ASName = %q", got)
	}
	if got := m.LookupASName("google llc"); !slices.Equal(got, []uint32{15169}) {
		t.Errorf("LookupASName = %v", got)
	}
	if got := m.SearchAS("O", 0); len(got) != 2 || got[0].Number != 13335 || got[1].Name != "Google LLC" {
		t.Errorf("SearchAS = %v", got)
	}
	if got := m.SearchAS("o", 1); len(got) != 1 {
		t.Errorf("SearchAS with limit = %v", got)
	}
	names := map[uint32]string{}
	for n, name := range m.ASNames() {
		names[n] = name
	}
	if len(names) != 2 {
		t.Errorf("ASNames = %v", names)
	}
	if got := m.CountryName("ie"); got != "Ireland" {
		t.Errorf("CountryName = %q", got)
	}
	for _, name := range []string{"ireland", "IE", "ie"} {
		if code, ok := m.LookupCountryName(name); !ok || code != "IE" {
			t.Errorf("LookupCountryName(%q) = %q, %v", name, code, ok)
		}
	}
}

func TestFallsBackToLastMonth(t *testing.T) {
	f := newFixture(t)
	f.clock.now = time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	m := f.manager(t)

	m.CheckNow(context.Background())
	st := statusOf(t, m, DatasetASN)
	if !st.Loaded || st.Version != "2026-11" || st.State != StateOK {
		t.Fatalf("status = %+v", st)
	}

	// The December release is due, but checks back off while it is missing.
	f.srv.takeRequests()
	f.clock.Advance(time.Hour)
	m.CheckNow(context.Background())
	if r := f.srv.takeRequests(); len(r) != 0 {
		t.Errorf("check within the retry interval made requests: %v", r)
	}

	// Once DB-IP publishes it, it replaces the old release on disk.
	newAS := testAS{"1.1.1.0/24": {Number: 64500, Organization: "Example Networks"}}
	f.srv.publish("2026-12", buildASDB(t, newAS), buildCountryDB(t, defaultCountries))
	f.clock.Advance(retryStale)
	m.CheckNow(context.Background())
	if got := m.LookupAS(cloudflare); got != 64500 {
		t.Errorf("LookupAS after the update = %d", got)
	}
	if st := statusOf(t, m, DatasetASN); st.Version != "2026-12" {
		t.Errorf("status = %+v", st)
	}
	if got := storedFiles(t, f.dir); !slices.Contains(got, "dbip-asn-lite-2026-12.mmdb") || slices.Contains(got, "dbip-asn-lite-2026-11.mmdb") {
		t.Errorf("stored files = %v", got)
	}
}

func TestNothingPublished(t *testing.T) {
	f := newFixture(t)
	m := f.manager(t)

	m.CheckNow(context.Background())
	st := statusOf(t, m, DatasetASN)
	if st.Loaded || st.State != StateError || !strings.Contains(st.Message, "2026-11 or 2026-10") {
		t.Errorf("status = %+v", st)
	}
	if m.LookupAS(cloudflare) != 0 {
		t.Error("LookupAS returned data")
	}

	// Without data, the retry comes sooner than with stale data.
	f.srv.takeRequests()
	f.clock.Advance(retryMissing)
	m.CheckNow(context.Background())
	if r := f.srv.takeRequests(); !slices.Contains(r, "/dbip/dbip-asn-lite-2026-11.mmdb.gz") {
		t.Errorf("retry requests = %v", r)
	}
}

func TestOffline(t *testing.T) {
	f := newFixture(t)
	f.srv.srv.Close() // Connections are now refused.
	m := f.manager(t)

	m.CheckNow(context.Background())

	for _, name := range []string{DatasetASN, DatasetCountry} {
		st := statusOf(t, m, name)
		if st.Loaded || st.State != StateOffline || st.Message == "" {
			t.Errorf("%s status = %+v", name, st)
		}
	}
	if m.LookupAS(cloudflare) != 0 || m.LookupCountry(cloudflare) != "" {
		t.Error("lookups returned data while offline")
	}

	// The built-in IANA registry still works.
	st := statusOf(t, m, DatasetIANA)
	if !st.Loaded || st.State != StateOffline || st.Version != iana.Embedded().Version() {
		t.Errorf("IANA status = %+v", st)
	}
	if got := m.IANA().ServiceName(iana.ProtocolTCP, 443); got != "HTTPS" {
		t.Errorf("ServiceName = %q", got)
	}
}

func TestCorruptDownload(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	m := f.manager(t)
	m.CheckNow(context.Background())

	// A broken December release must not replace November's.
	f.clock.now = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	f.srv.set("/dbip/dbip-asn-lite-2026-12.mmdb.gz", gzipBytes(t, []byte("corrupt data")))
	f.srv.set("/dbip/dbip-country-lite-2026-12.mmdb.gz", []byte("not gzip"))
	m.CheckNow(context.Background())

	for _, name := range []string{DatasetASN, DatasetCountry} {
		st := statusOf(t, m, name)
		if !st.Loaded || st.Version != "2026-11" || st.State != StateError || st.Message == "" {
			t.Errorf("%s status = %+v", name, st)
		}
	}
	if got := m.LookupAS(cloudflare); got != 13335 {
		t.Errorf("LookupAS = %d", got)
	}
	if got := storedFiles(t, f.dir); slices.ContainsFunc(got, func(n string) bool { return strings.Contains(n, "2026-12") }) {
		t.Errorf("corrupt files were stored: %v", got)
	}
}

func TestServerError(t *testing.T) {
	f := newFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	m := New(Options{DataDir: f.dir, Client: srv.Client(), DBIPURL: srv.URL, Now: f.clock.Now,
		IANAServicesURL: srv.URL, IANAProtocolsURL: srv.URL,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	m.CheckNow(context.Background())
	st := statusOf(t, m, DatasetCountry)
	if st.State != StateError || !strings.Contains(st.Message, "HTTP 503") {
		t.Errorf("status = %+v", st)
	}
}

func TestReloadFromDisk(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	f.manager(t).CheckNow(context.Background())

	// A restarted process loads the stored files and stored status without
	// downloading anything.
	f.srv.takeRequests()
	m := f.manager(t)
	if got := m.LookupAS(cloudflare); got != 13335 {
		t.Errorf("LookupAS = %d", got)
	}
	if got := m.IANA().ServiceName(iana.ProtocolUDP, 4242); got != "MYSERVICE" {
		t.Errorf("IANA service = %q", got)
	}
	st := statusOf(t, m, DatasetCountry)
	if !st.Loaded || st.Version != "2026-11" || st.State != StateOK || st.CheckedAt.IsZero() {
		t.Errorf("status = %+v", st)
	}
	m.CheckNow(context.Background())
	if r := f.srv.takeRequests(); len(r) != 0 {
		t.Errorf("restart made requests: %v", r)
	}
}

func TestReloadIgnoresBadFiles(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	for name, data := range map[string]string{
		"dbip-asn-lite-2026-12.mmdb":     "corrupt",
		"dbip-asn-lite-latest.mmdb":      "ignored name",
		"dbip-country-lite-2026-1.mmdb":  "ignored name",
		"dbip-country-lite-2026-10.mmdb": "corrupt",
	} {
		if err := os.WriteFile(filepath.Join(f.dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := f.manager(t)
	if st := statusOf(t, m, DatasetASN); st.Loaded {
		t.Fatalf("corrupt file was loaded: %+v", st)
	}

	m.CheckNow(context.Background())
	if got := m.LookupAS(cloudflare); got != 13335 {
		t.Errorf("LookupAS = %d", got)
	}
	// The corrupt files were replaced; files with other names were left alone.
	got := storedFiles(t, f.dir)
	want := []string{"dbip-asn-lite-2026-11.mmdb", "dbip-asn-lite-latest.mmdb", "dbip-country-lite-2026-1.mmdb", "dbip-country-lite-2026-11.mmdb", "iana"}
	if !slices.Equal(got, want) {
		t.Errorf("stored files = %v, want %v", got, want)
	}
}

func TestOlderIANADownloadIsIgnored(t *testing.T) {
	f := newFixture(t)
	f.srv.modified = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	m := f.manager(t)
	m.CheckNow(context.Background())

	st := statusOf(t, m, DatasetIANA)
	if st.State != StateOK || st.Version != iana.Embedded().Version() || !st.UpdatedAt.IsZero() {
		t.Errorf("IANA status = %+v", st)
	}
	if m.IANA() != iana.Embedded() {
		t.Error("an older download replaced the built-in registry")
	}
}

func TestUnwritableDataDir(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	// A file where the data directory should be makes every write fail.
	f.dir = filepath.Join(f.dir, "file")
	if err := os.WriteFile(f.dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m := f.manager(t)
	m.CheckNow(context.Background())

	// The downloaded data is used even though it could not be stored.
	if got := m.LookupAS(cloudflare); got != 13335 {
		t.Errorf("LookupAS = %d", got)
	}
	if st := statusOf(t, m, DatasetASN); !st.Loaded || st.State != StateOK {
		t.Errorf("status = %+v", st)
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	m := f.manager(t)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()

	// Lookups run concurrently with the first update.
	deadline := time.Now().Add(10 * time.Second)
	for m.LookupAS(cloudflare) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the update never finished")
		}
		_ = m.LookupCountry(google6)
		_ = m.Status()
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestCanceledCheckRecordsNothing(t *testing.T) {
	f := newFixture(t)
	m := f.manager(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.CheckNow(ctx)
	if st := statusOf(t, m, DatasetASN); st.State != StatePending || !st.CheckedAt.IsZero() {
		t.Errorf("status = %+v", st)
	}
	if len(f.store.rows) != 0 {
		t.Errorf("stored = %v", f.store.rows)
	}
}

func TestClassify(t *testing.T) {
	if got := classify(context.DeadlineExceeded); got != StateOffline {
		t.Errorf("classify(deadline) = %s", got)
	}
	if got := classify(io.ErrUnexpectedEOF); got != StateError {
		t.Errorf("classify(EOF) = %s", got)
	}
}

func TestBrokenReleaseFallsBackWhenNothingLoaded(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-10", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	f.srv.set("/dbip/dbip-asn-lite-2026-11.mmdb.gz", gzipBytes(t, []byte("half uploaded")))
	m := f.manager(t)
	m.CheckNow(context.Background())

	st := statusOf(t, m, DatasetASN)
	if !st.Loaded || st.Version != "2026-10" || st.State != StateOK {
		t.Errorf("status = %+v", st)
	}
	if got := m.LookupAS(cloudflare); got != 13335 {
		t.Errorf("LookupAS = %d", got)
	}
}

func TestBrokenReleaseReportsItsError(t *testing.T) {
	f := newFixture(t)
	f.srv.set("/dbip/dbip-asn-lite-2026-11.mmdb.gz", gzipBytes(t, []byte("half uploaded")))
	m := f.manager(t)
	m.CheckNow(context.Background())

	// Last month is not published either, but the broken file is the
	// more useful explanation.
	st := statusOf(t, m, DatasetASN)
	if st.Loaded || st.State != StateError || !strings.Contains(st.Message, "2026-11.mmdb.gz") {
		t.Errorf("status = %+v", st)
	}
}

func TestRestartRetriesMissingDataAtOnce(t *testing.T) {
	f := newFixture(t)
	m := f.manager(t)
	m.CheckNow(context.Background()) // Nothing is published: a failed check.

	// Internet access is fixed and Flowalyzer restarted a few minutes
	// later, well within the retry interval of the stored failure.
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	f.clock.Advance(5 * time.Minute)
	m = f.manager(t)
	m.CheckNow(context.Background())
	if got := m.LookupAS(cloudflare); got != 13335 {
		t.Errorf("LookupAS after restart = %d", got)
	}
}

func TestLoadRemovesTempFiles(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{".dbip-asn-lite-2026-11.mmdb.123.tmp", "iana/.VERSION.456.tmp", "keep.txt"} {
		path := filepath.Join(f.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.manager(t)
	if got := storedFiles(t, f.dir); !slices.Equal(got, []string{"iana", "keep.txt"}) {
		t.Errorf("files = %v", got)
	}
	if got := storedFiles(t, filepath.Join(f.dir, "iana")); len(got) != 0 {
		t.Errorf("iana files = %v", got)
	}
}

func TestRequestCheckChecksEveryDatasetNow(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	m := f.manager(t)
	if m.Checking() {
		t.Fatal("Checking before Run")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	waitIdle := func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for m.Checking() || m.LookupAS(cloudflare) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the check never finished")
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitIdle()
	f.srv.takeRequests()

	// Nothing is due an hour later, but a requested check looks anyway.
	f.clock.Advance(time.Hour)
	m.RequestCheck()
	if !m.Checking() {
		t.Error("Checking = false right after RequestCheck")
	}
	m.RequestCheck() // Merged with the pending request.
	waitIdle()

	requests := f.srv.takeRequests()
	if !slices.ContainsFunc(requests, func(r string) bool { return strings.Contains(r, "/iana/") }) {
		t.Errorf("requests = %v, want the IANA registries", requests)
	}
	for _, st := range m.Status() {
		if !st.CheckedAt.Equal(f.clock.Now()) || st.State != StateOK {
			t.Errorf("status after a requested check = %+v", st)
		}
	}
}

func TestRequestCheckDuringACheckRunsAnother(t *testing.T) {
	f := newFixture(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	m := f.manager(t)

	// A scheduled check is under way when the request arrives: the request
	// is queued, not dropped, and Checking stays true until it is done.
	m.checkMu.Lock()
	m.checkRunning = true
	m.checkMu.Unlock()
	m.RequestCheck()
	m.checkMu.Lock()
	m.checkRunning = false
	m.checkMu.Unlock()
	if !m.Checking() {
		t.Fatal("Checking = false with a request queued")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	// Run's first pass is scheduled; the queued request then forces a
	// second one, which ends with nothing pending.
	deadline := time.Now().Add(10 * time.Second)
	for {
		m.checkMu.Lock()
		pending := m.checkPending
		m.checkMu.Unlock()
		if !pending && !m.Checking() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the requested check never ran")
		}
		time.Sleep(time.Millisecond)
	}
}
