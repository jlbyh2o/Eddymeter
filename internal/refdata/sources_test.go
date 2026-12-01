package refdata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testAccountID  = "123456"
	testLicenseKey = "good_license_key"
	testToken      = "goodtoken123"
)

var (
	quad9       = netip.MustParseAddr("9.9.9.9")
	maxMindCfg  = GeoConfig{Source: SourceMaxMind, MaxMindAccountID: testAccountID, MaxMindLicenseKey: testLicenseKey}
	ipinfoCfg   = GeoConfig{Source: SourceIPinfo, IPinfoToken: testToken}
	ip2locCfg   = GeoConfig{Source: SourceIP2Location, IP2LocationToken: testToken}
	maxMindASes = testAS{
		"1.1.1.0/24": {Number: 13335, Organization: "Cloudflare, Inc."},
		"9.9.9.0/24": {Number: 19281, Organization: "Quad9"},
	}
	maxMindCountries = testCountries{"1.1.1.0/24": "AU", "9.9.9.0/24": "DE"}
)

// fakeGeoServer serves MaxMind and IPinfo downloads.
type fakeGeoServer struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// maxMind maps an edition ID to its newest release.
	maxMind map[string]maxMindRelease
	// ipinfo is the IPinfo Lite file; nil gets 404.
	ipinfo   []byte
	requests []string
	// storage, if set, is the base URL MaxMind downloads redirect to.
	storage string
	// noDisposition leaves the file name out of MaxMind HEAD responses.
	noDisposition bool
	// ip2location maps an IP2Location download code to its ZIP file.
	ip2location map[string][]byte
	// ip2locationReply, if set, is sent as text instead of any database.
	ip2locationReply string
}

type maxMindRelease struct {
	date string // YYYYMMDD
	data []byte // the MMDB file
}

func newFakeGeoServer(t *testing.T) *fakeGeoServer {
	t.Helper()
	f := &fakeGeoServer{t: t, maxMind: map[string]maxMindRelease{}, ip2location: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGeoServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	if !strings.HasPrefix(r.Header.Get("User-Agent"), "Eddymeter/") {
		f.t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/maxmind/"):
		f.serveMaxMind(w, r)
	case strings.HasPrefix(r.URL.Path, "/storage/"):
		// MaxMind redirects downloads to a storage host.
		edition, date, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/storage/"), ".tar.gz"), "_")
		rel, ok := f.maxMind[edition]
		if !ok || rel.date != date {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(tarGz(f.t, edition+"_"+date, edition+".mmdb", rel.data))
	case r.URL.Path == "/ipinfo/ipinfo_lite.mmdb":
		if r.URL.Query().Get("token") != testToken {
			http.Error(w, "Unknown token", http.StatusForbidden)
			return
		}
		if f.ipinfo == nil {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", len(f.ipinfo)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(f.ipinfo[:1])
			return
		}
		_, _ = w.Write(f.ipinfo)
	case r.URL.Path == "/ip2location/download":
		// Refusals are text with status 200.
		code := r.URL.Query().Get("file")
		switch {
		case r.URL.Query().Get("token") != testToken:
			_, _ = io.WriteString(w, "NO PERMISSION")
		case f.ip2locationReply != "":
			_, _ = io.WriteString(w, f.ip2locationReply)
		case f.ip2location[code] == nil:
			_, _ = io.WriteString(w, "INVALID DATABASE CODE")
		default:
			http.Redirect(w, r, "/ip2storage/"+code+".ZIP", http.StatusFound)
		}
	case strings.HasPrefix(r.URL.Path, "/ip2storage/"):
		data := f.ip2location[strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/ip2storage/"), ".ZIP")]
		if data == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(data)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeGeoServer) serveMaxMind(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok || user != testAccountID || pass != testLicenseKey {
		w.Header().Set("WWW-Authenticate", `Basic realm="geoip-download"`)
		http.Error(w, "Your account ID or license key could not be authenticated.", http.StatusUnauthorized)
		return
	}
	edition, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/maxmind/"), "/download")
	rel, found := f.maxMind[edition]
	if !ok || !found || r.URL.Query().Get("suffix") != "tar.gz" {
		http.Error(w, fmt.Sprintf("Database edition %q not found", edition), http.StatusNotFound)
		return
	}
	if d := r.URL.Query().Get("date"); d != "" && d != rel.date {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	name := edition + "_" + rel.date + ".tar.gz"
	if r.Method == http.MethodHead {
		if !f.noDisposition {
			w.Header().Set("Content-Disposition", "attachment; filename="+name)
		}
		// The upload, a day after the build.
		built, _ := time.Parse("20060102", rel.date)
		w.Header().Set("Last-Modified", built.AddDate(0, 0, 1).Format(http.TimeFormat))
		return
	}
	http.Redirect(w, r, f.storage+"/storage/"+name, http.StatusFound)
}

func (f *fakeGeoServer) publishMaxMind(date string, asData, countryData []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if asData != nil {
		f.maxMind["GeoLite2-ASN"] = maxMindRelease{date: date, data: asData}
	}
	if countryData != nil {
		f.maxMind["GeoLite2-Country"] = maxMindRelease{date: date, data: countryData}
	}
}

func (f *fakeGeoServer) publishIPinfo(data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ipinfo = data
}

func (f *fakeGeoServer) takeRequests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.requests
	f.requests = nil
	return r
}

// geoManager returns a manager of the fixture that downloads MaxMind and
// IPinfo data from geo.
func (f *fixture) geoManager(t *testing.T, geo *fakeGeoServer, cfg GeoConfig) *Manager {
	t.Helper()
	var store StatusStore = f.store
	if f.statusStore != nil {
		store = f.statusStore
	}
	m := New(Options{
		DataDir:          f.dir,
		Store:            store,
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		Client:           f.srv.srv.Client(),
		Geo:              cfg,
		DBIPURL:          f.srv.srv.URL + "/dbip/",
		MaxMindURL:       geo.srv.URL + "/maxmind/",
		IPinfoURL:        geo.srv.URL + "/ipinfo/ipinfo_lite.mmdb",
		IP2LocationURL:   geo.srv.URL + "/ip2location/download",
		IANAServicesURL:  f.srv.srv.URL + "/iana/services.csv",
		IANAProtocolsURL: f.srv.srv.URL + "/iana/protocols.csv",
		Now:              f.clock.Now,
	})
	m.Load(context.Background())
	return m
}

func publishMaxMindDefaults(t *testing.T, geo *fakeGeoServer, date string) {
	t.Helper()
	geo.publishMaxMind(date, buildASDBType(t, "GeoLite2-ASN", maxMindASes), buildCountryDBType(t, "GeoLite2-Country", maxMindCountries))
}

func geoFiles(t *testing.T, dir string) []string {
	t.Helper()
	return slices.DeleteFunc(storedFiles(t, dir), func(n string) bool { return n == "iana" })
}

func checkGeoStatus(t *testing.T, m *Manager, state State, source, version string) {
	t.Helper()
	for _, name := range []string{DatasetASN, DatasetCountry} {
		st := statusOf(t, m, name)
		if st.State != state || st.Source != source || st.Version != version {
			t.Errorf("%s status = %+v, want state %s, source %q, version %q", name, st, state, source, version)
		}
	}
}

func TestMaxMindDownload(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	publishMaxMindDefaults(t, geo, "20261110")
	m := f.geoManager(t, geo, maxMindCfg)

	if st := statusOf(t, m, DatasetASN); st.Source != "MaxMind GeoLite" || st.SourceID != SourceMaxMind || st.Loaded {
		t.Fatalf("initial status = %+v", st)
	}
	m.CheckNow(context.Background())

	if got := m.LookupAS(quad9); got != 19281 {
		t.Errorf("LookupAS = %d", got)
	}
	if got := m.LookupCountry(quad9); got != "DE" {
		t.Errorf("LookupCountry = %q", got)
	}
	if got := m.ASName(19281); got != "Quad9" {
		t.Errorf("ASName = %q", got)
	}
	checkGeoStatus(t, m, StateOK, "MaxMind GeoLite", "2026-11-10")
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"geolite2-asn-2026-11-10.mmdb", "geolite2-country-2026-11-10.mmdb"}) {
		t.Errorf("stored files = %v", got)
	}
	if got := geo.takeRequests(); !slices.Equal(got, []string{
		"HEAD /maxmind/GeoLite2-ASN/download", "GET /maxmind/GeoLite2-ASN/download", "GET /storage/GeoLite2-ASN_20261110.tar.gz",
		"HEAD /maxmind/GeoLite2-Country/download", "GET /maxmind/GeoLite2-Country/download", "GET /storage/GeoLite2-Country_20261110.tar.gz",
	}) {
		t.Errorf("requests = %v", got)
	}

	// Within a day, nothing is checked.
	f.clock.Advance(23 * time.Hour)
	m.CheckNow(context.Background())
	if got := geo.takeRequests(); len(got) != 0 {
		t.Errorf("requests within a day = %v", got)
	}

	// A day later, the build date is checked, without a download.
	f.clock.Advance(2 * time.Hour)
	m.CheckNow(context.Background())
	if got := geo.takeRequests(); !slices.Equal(got, []string{"HEAD /maxmind/GeoLite2-ASN/download", "HEAD /maxmind/GeoLite2-Country/download"}) {
		t.Errorf("requests for an unchanged release = %v", got)
	}

	// A new release replaces the stored one.
	geo.publishMaxMind("20261113", buildASDBType(t, "GeoLite2-ASN", testAS{"9.9.9.0/24": {Number: 19281, Organization: "Quad9 Foundation"}}), nil)
	f.clock.Advance(25 * time.Hour)
	m.CheckNow(context.Background())
	if got := m.ASName(19281); got != "Quad9 Foundation" {
		t.Errorf("ASName after update = %q", got)
	}
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"geolite2-asn-2026-11-13.mmdb", "geolite2-country-2026-11-10.mmdb"}) {
		t.Errorf("stored files after update = %v", got)
	}

	// After a restart, the stored files are loaded.
	m2 := f.geoManager(t, geo, maxMindCfg)
	if m2.LookupAS(quad9) != 19281 || m2.LookupCountry(quad9) != "DE" {
		t.Error("stored MaxMind data was not loaded")
	}
}

func TestMaxMindRejectedKey(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	publishMaxMindDefaults(t, geo, "20261110")
	m := f.geoManager(t, geo, GeoConfig{Source: SourceMaxMind, MaxMindAccountID: testAccountID, MaxMindLicenseKey: "wrong"})
	m.CheckNow(context.Background())

	st := statusOf(t, m, DatasetASN)
	if st.State != StateRejected || st.Loaded || !strings.Contains(st.Message, "did not accept the account ID and license key") {
		t.Errorf("status = %+v", st)
	}
	if strings.Contains(st.Message, "wrong") {
		t.Errorf("message reveals the key: %q", st.Message)
	}
	// Only the build date checks were made, no downloads.
	if got := geo.takeRequests(); !slices.Equal(got, []string{"HEAD /maxmind/GeoLite2-ASN/download", "HEAD /maxmind/GeoLite2-Country/download"}) {
		t.Errorf("requests = %v", got)
	}
	// A rejected key is not tried again for hours, even though nothing is
	// loaded.
	f.clock.Advance(2 * time.Hour)
	m.CheckNow(context.Background())
	if got := geo.takeRequests(); len(got) != 0 {
		t.Errorf("retried a rejected key after 2 hours: %v", got)
	}
}

func TestIPinfoDownload(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	geo.publishIPinfo(buildIPinfoDB(t, defaultIPinfo, "2026-11-14"))
	m := f.geoManager(t, geo, ipinfoCfg)
	m.CheckNow(context.Background())

	tests := []struct {
		addr    netip.Addr
		as      uint32
		country string
	}{
		{cloudflare, 13335, "AU"},
		{google6, 15169, "US"},
		{netip.MustParseAddr("2a00:1450::1"), 0, "IE"},
		{quad9, 19281, "CH"},
	}
	for _, tt := range tests {
		if got := m.LookupAS(tt.addr); got != tt.as {
			t.Errorf("LookupAS(%s) = %d, want %d", tt.addr, got, tt.as)
		}
		if got := m.LookupCountry(tt.addr); got != tt.country {
			t.Errorf("LookupCountry(%s) = %q, want %q", tt.addr, got, tt.country)
		}
	}
	if got := m.CountryName("ch"); got != "Switzerland" {
		t.Errorf("CountryName = %q", got)
	}
	if got := m.LookupASName("quad9"); !slices.Equal(got, []uint32{19281}) {
		t.Errorf("LookupASName = %v", got)
	}
	checkGeoStatus(t, m, StateOK, "IPinfo Lite", "2026-11-14")
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"ipinfo-lite-2026-11-14.mmdb"}) {
		t.Errorf("stored files = %v", got)
	}
	geo.takeRequests()

	// The database is downloaded again after a week, and an unchanged one
	// is not installed again.
	f.clock.Advance(6 * 24 * time.Hour)
	m.CheckNow(context.Background())
	if got := geo.takeRequests(); len(got) != 0 {
		t.Errorf("requests within a week = %v", got)
	}
	changed := m.ASNamesChanged()
	f.clock.Advance(25 * time.Hour)
	m.CheckNow(context.Background())
	if got := geo.takeRequests(); len(got) != 1 {
		t.Errorf("requests after a week = %v", got)
	}
	select {
	case <-changed:
		t.Error("an unchanged database was installed again")
	default:
	}
	if st := statusOf(t, m, DatasetASN); !st.CheckedAt.Equal(f.clock.Now()) || st.UpdatedAt.Equal(f.clock.Now()) {
		t.Errorf("status after an unchanged download = %+v", st)
	}

	// After a restart, the stored file is loaded.
	m2 := f.geoManager(t, geo, ipinfoCfg)
	if m2.LookupAS(quad9) != 19281 || m2.LookupCountry(quad9) != "CH" {
		t.Error("stored IPinfo data was not loaded")
	}
}

func TestSwitchSources(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	publishMaxMindDefaults(t, geo, "20261110")
	geo.publishIPinfo(buildIPinfoDB(t, defaultIPinfo, "2026-11-14"))
	m := f.geoManager(t, geo, GeoConfig{})
	m.CheckNow(ctx)
	checkGeoStatus(t, m, StateOK, "DB-IP Lite", "2026-11")

	// A switch to MaxMind with a wrong key keeps the DB-IP data in use.
	m.SetGeoConfig(GeoConfig{Source: SourceMaxMind, MaxMindAccountID: testAccountID, MaxMindLicenseKey: "wrong"})
	if !m.Checking() {
		t.Error("SetGeoConfig did not request a check")
	}
	m.CheckNow(ctx)
	if m.LookupAS(quad9) != 0 || m.LookupAS(cloudflare) != 13335 {
		t.Error("the DB-IP data was replaced after a failed switch")
	}
	checkGeoStatus(t, m, StateRejected, "DB-IP Lite", "2026-11")
	if msg := statusOf(t, m, DatasetCountry).Message; !strings.Contains(msg, "The DB-IP Lite data stays in use until MaxMind GeoLite downloads.") {
		t.Errorf("message = %q", msg)
	}
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"dbip-asn-lite-2026-11.mmdb", "dbip-country-lite-2026-11.mmdb"}) {
		t.Errorf("stored files after a failed switch = %v", got)
	}

	// After a restart, the DB-IP data is still used until MaxMind
	// downloads.
	restarted := f.geoManager(t, geo, m.GeoConfig())
	if restarted.LookupAS(cloudflare) != 13335 || restarted.LookupCountry(cloudflare) != "AU" {
		t.Error("the DB-IP data was not loaded after a restart")
	}
	if st := statusOf(t, restarted, DatasetASN); st.Source != "DB-IP Lite" || !st.Loaded {
		t.Errorf("status after a restart = %+v", st)
	}

	// With the right key, the switch happens and AS names change.
	changed := m.ASNamesChanged()
	m.SetGeoConfig(maxMindCfg)
	m.CheckNow(ctx)
	if m.LookupAS(quad9) != 19281 || m.LookupCountry(quad9) != "DE" {
		t.Error("the MaxMind data is not in use")
	}
	select {
	case <-changed:
	default:
		t.Error("AS names were not reported as changed")
	}
	checkGeoStatus(t, m, StateOK, "MaxMind GeoLite", "2026-11-10")
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"geolite2-asn-2026-11-10.mmdb", "geolite2-country-2026-11-10.mmdb"}) {
		t.Errorf("stored files after the switch = %v", got)
	}

	// Then to IPinfo, which replaces both datasets with one file.
	m.SetGeoConfig(ipinfoCfg)
	m.CheckNow(ctx)
	if m.LookupCountry(quad9) != "CH" || m.ASName(19281) != "Quad9" {
		t.Error("the IPinfo data is not in use")
	}
	checkGeoStatus(t, m, StateOK, "IPinfo Lite", "2026-11-14")
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"ipinfo-lite-2026-11-14.mmdb"}) {
		t.Errorf("stored files after the switch to IPinfo = %v", got)
	}

	// And back to DB-IP.
	m.SetGeoConfig(GeoConfig{Source: SourceDBIPLite})
	m.CheckNow(ctx)
	if m.LookupAS(quad9) != 0 || m.LookupAS(cloudflare) != 13335 {
		t.Error("the DB-IP data is not in use")
	}
	checkGeoStatus(t, m, StateOK, "DB-IP Lite", "2026-11")
}

func TestSwitchIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	// MaxMind has an AS database but no country database.
	geo.publishMaxMind("20261110", buildASDBType(t, "GeoLite2-ASN", maxMindASes), nil)
	m := f.geoManager(t, geo, GeoConfig{})
	m.CheckNow(ctx)

	m.SetGeoConfig(maxMindCfg)
	m.CheckNow(ctx)
	if m.LookupAS(quad9) != 0 || m.LookupAS(cloudflare) != 13335 {
		t.Error("the AS data was switched although the country data failed")
	}
	checkGeoStatus(t, m, StateError, "DB-IP Lite", "2026-11")
	if msg := statusOf(t, m, DatasetASN).Message; !strings.Contains(msg, "HTTP 404") || !strings.Contains(msg, "stays in use") {
		t.Errorf("message = %q", msg)
	}

	// Once the country database is published, the retry switches both,
	// without downloading the AS database again.
	geo.takeRequests()
	geo.publishMaxMind("20261110", nil, buildCountryDBType(t, "GeoLite2-Country", maxMindCountries))
	f.clock.Advance(retryMissing)
	m.CheckNow(ctx)
	if m.LookupAS(quad9) != 19281 || m.LookupCountry(quad9) != "DE" {
		t.Error("the retry did not switch")
	}
	if got := geo.takeRequests(); !slices.Equal(got, []string{
		"HEAD /maxmind/GeoLite2-ASN/download",
		"HEAD /maxmind/GeoLite2-Country/download", "GET /maxmind/GeoLite2-Country/download", "GET /storage/GeoLite2-Country_20261110.tar.gz",
	}) {
		t.Errorf("requests of the retry = %v", got)
	}
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"geolite2-asn-2026-11-10.mmdb", "geolite2-country-2026-11-10.mmdb"}) {
		t.Errorf("stored files = %v", got)
	}
}

func TestStorageHostRefusalIsNotARejectedKey(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	publishMaxMindDefaults(t, geo, "20261110")
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "AccessDenied", http.StatusForbidden)
	}))
	t.Cleanup(storage.Close)
	geo.storage = storage.URL
	m := f.geoManager(t, geo, maxMindCfg)
	m.CheckNow(context.Background())

	st := statusOf(t, m, DatasetASN)
	if st.State != StateError || !strings.Contains(st.Message, "HTTP 403") {
		t.Errorf("status = %+v, want an error that is not a rejected key", st)
	}
}

func TestMaxMindVersionFromLastModified(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	geo.noDisposition = true
	publishMaxMindDefaults(t, geo, "20261110")
	m := f.geoManager(t, geo, maxMindCfg)
	m.CheckNow(context.Background())

	// Without a file name, the version is the Last-Modified date, which is
	// not a release date, so the newest release is downloaded.
	checkGeoStatus(t, m, StateOK, "MaxMind GeoLite", "2026-11-11")
	if m.LookupAS(quad9) != 19281 {
		t.Error("the MaxMind data is not in use")
	}
}

func TestCredentialsOfOtherSourcesDontTriggerAChange(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	m := f.geoManager(t, geo, GeoConfig{})
	m.SetGeoConfig(GeoConfig{Source: SourceDBIPLite, MaxMindLicenseKey: "unused", IPinfoToken: "unused"})
	if m.Checking() {
		t.Error("credentials of unselected sources requested a check")
	}
	if m.GeoConfig() != (GeoConfig{Source: SourceDBIPLite}) {
		t.Errorf("GeoConfig = %+v", m.GeoConfig())
	}
}

func TestTestCredentials(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	publishMaxMindDefaults(t, geo, "20261110")
	geo.publishIPinfo(buildIPinfoDB(t, defaultIPinfo))
	m := f.geoManager(t, geo, GeoConfig{})
	ctx := context.Background()

	tests := []struct {
		name     string
		cfg      GeoConfig
		rejected bool
		want     string
	}{
		{"DB-IP needs none", GeoConfig{Source: SourceDBIPLite}, false, ""},
		{"MaxMind", maxMindCfg, false, ""},
		{"MaxMind wrong key", GeoConfig{Source: SourceMaxMind, MaxMindAccountID: testAccountID, MaxMindLicenseKey: "nope"}, true, "did not accept"},
		{"MaxMind no key", GeoConfig{Source: SourceMaxMind, MaxMindAccountID: testAccountID}, true, "enter a MaxMind account ID and license key"},
		{"IPinfo", ipinfoCfg, false, ""},
		{"IPinfo wrong token", GeoConfig{Source: SourceIPinfo, IPinfoToken: "nope"}, true, "did not accept the access token"},
		{"IPinfo no token", GeoConfig{Source: SourceIPinfo}, true, "enter an IPinfo access token"},
		// Only whether the token is set: testing it would be a download.
		{"IP2Location", ip2locCfg, false, ""},
		{"IP2Location no token", GeoConfig{Source: SourceIP2Location}, true, "enter an IP2Location download token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := m.TestCredentials(ctx, tt.cfg)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("TestCredentials = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) || errors.Is(err, ErrRejected) != tt.rejected {
				t.Fatalf("TestCredentials = %v, want %q (rejected %v)", err, tt.want, tt.rejected)
			}
		})
	}

	// Testing downloads nothing: the MaxMind check is a HEAD request and
	// the IPinfo check asks for one byte.
	for _, r := range geo.takeRequests() {
		if strings.Contains(r, "/storage/") || strings.HasPrefix(r, "GET /maxmind/") || strings.Contains(r, "/ip2") {
			t.Errorf("testing credentials made a download request: %s", r)
		}
	}
	if m.asn.Load() != nil {
		t.Error("testing credentials loaded data")
	}
}

func TestTokenIsNotRevealed(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	m := f.geoManager(t, geo, ipinfoCfg)
	// A server that can't be reached makes the HTTP client report the URL,
	// which holds the token.
	geo.srv.Close()

	err := m.TestCredentials(context.Background(), ipinfoCfg)
	if err == nil || strings.Contains(err.Error(), testToken) || !strings.Contains(err.Error(), "REDACTED") {
		t.Errorf("TestCredentials = %v", err)
	}
	if classify(err) != StateOffline {
		t.Errorf("classify = %s, want offline", classify(err))
	}
	m.CheckNow(context.Background())
	if st := statusOf(t, m, DatasetASN); st.State != StateOffline || st.Message == "" || strings.Contains(st.Message, testToken) {
		t.Errorf("status = %+v", st)
	}
}

func TestParseASN(t *testing.T) {
	tests := map[string]uint32{"AS13335": 13335, "as15169": 15169, "19281": 19281, "": 0, "AS": 0, "ASX": 0, "AS99999999999": 0}
	for in, want := range tests {
		if got := parseASN(in); got != want {
			t.Errorf("parseASN(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestErrorBody(t *testing.T) {
	tests := map[string]string{
		"Invalid edition ID\n":         "Invalid edition ID",
		"<html><body>no</body></html>": "",
		"":                             "",
		strings.Repeat("a", 300):       strings.Repeat("a", maxErrorBody) + "…",
		"a" + strings.Repeat("é", 150): "a" + strings.Repeat("é", (maxErrorBody-1)/2) + "…",
	}
	for in, want := range tests {
		if got := errorBody(strings.NewReader(in)); got != want {
			t.Errorf("errorBody(%.20q) = %q, want %q", in, got, want)
		}
	}
}

func TestSources(t *testing.T) {
	got := Sources()
	if len(got) != 4 || got[0].ID != DefaultSource || got[1].ID != SourceMaxMind || got[2].ID != SourceIPinfo ||
		got[3].ID != SourceIP2Location {
		t.Errorf("Sources = %v", got)
	}
	if SourceName("unknown") != "DB-IP Lite" {
		t.Error("an unknown source is not the default")
	}
	if !errors.Is(rejected(errors.New("x")), ErrRejected) {
		t.Error("rejected errors don't match ErrRejected")
	}
}
