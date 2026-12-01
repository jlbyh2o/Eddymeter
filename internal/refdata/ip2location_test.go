package refdata

import (
	"archive/zip"
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// zipFile returns a ZIP file holding the given files.
func zipFile(t testing.TB, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// publishIP2Location publishes LITE databases built on the given day, laid
// out like IP2Location's: GeoLite2 types and fields, in a ZIP file with a
// license and a readme.
func (f *fakeGeoServer) publishIP2Location(t *testing.T, day string, ases testAS, countries testCountries) {
	t.Helper()
	built, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	asTree := newTreeBuilt(t, "GeoLite2-ASN", built.Add(12*time.Hour))
	for cidr, rec := range ases {
		insertAS(t, asTree, cidr, rec)
	}
	countryTree := newTreeBuilt(t, "GeoLite2-Country", built.Add(12*time.Hour))
	for cidr, code := range countries {
		insertCountry(t, countryTree, cidr, code)
	}
	pack := func(name string, data []byte) []byte {
		return zipFile(t, map[string][]byte{
			"LICENSE-CC-BY-SA-4.0.TXT": []byte("license"),
			"README_LITE.TXT":          []byte("readme"),
			name:                       data,
		})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ip2location["DBASNLITEMMDB"] = pack("IP2LOCATION-LITE-ASN.MMDB", writeTree(t, asTree))
	f.ip2location["DB1LITEMMDB"] = pack("IP2LOCATION-LITE-DB1.MMDB", writeTree(t, countryTree))
}

func (f *fakeGeoServer) setIP2LocationReply(reply string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ip2locationReply = reply
}

// at returns the fixture's clock set to a time.
func (f *fixture) at(t *testing.T, when string) {
	t.Helper()
	tm, err := time.Parse(time.DateTime, when)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(tm.Sub(f.clock.Now()))
}

var ip2locationDownloads = []string{
	"GET /ip2location/download", "GET /ip2storage/DBASNLITEMMDB.ZIP",
	"GET /ip2location/download", "GET /ip2storage/DB1LITEMMDB.ZIP",
}

func TestIP2LocationDownload(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t) // 2026-11-15 12:00 UTC
	geo := newFakeGeoServer(t)
	geo.publishIP2Location(t, "2026-10-31", maxMindASes, maxMindCountries)
	m := f.geoManager(t, geo, ip2locCfg)
	m.CheckNow(ctx)

	if m.LookupAS(quad9) != 19281 || m.LookupCountry(quad9) != "DE" || m.ASName(19281) != "Quad9" {
		t.Errorf("lookups = %d %q %q", m.LookupAS(quad9), m.LookupCountry(quad9), m.ASName(19281))
	}
	checkGeoStatus(t, m, StateOK, "IP2Location LITE", "2026-10-31")
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"ip2location-lite-asn-2026-10-31.mmdb", "ip2location-lite-db1-2026-10-31.mmdb"}) {
		t.Errorf("stored files = %v", got)
	}
	if got := geo.takeRequests(); !slices.Equal(got, ip2locationDownloads) {
		t.Errorf("requests = %v", got)
	}

	// The release of the 1st is loaded: nothing is downloaded until the
	// next one, even when asked to check now.
	f.at(t, "2026-11-15 23:00:00")
	m.CheckNow(ctx)
	m.check(ctx, true)
	if got := geo.takeRequests(); len(got) != 0 {
		t.Errorf("requests before the next release = %v", got)
	}

	// A day after the 15th, each file is downloaded once. This release is
	// unchanged, so it is not installed again or downloaded again until
	// the next one.
	f.at(t, "2026-11-16 01:00:00")
	m.CheckNow(ctx)
	if got := geo.takeRequests(); !slices.Equal(got, ip2locationDownloads) {
		t.Errorf("requests after the 15th = %v", got)
	}
	checkGeoStatus(t, m, StateOK, "IP2Location LITE", "2026-10-31")
	f.at(t, "2026-11-30 12:00:00")
	m.CheckNow(ctx)
	m.check(ctx, true)
	if got := geo.takeRequests(); len(got) != 0 {
		t.Errorf("requests after the release was checked = %v", got)
	}

	// The release of December 1st, built the day before, replaces it.
	geo.publishIP2Location(t, "2026-11-30", testAS{"9.9.9.0/24": {Number: 19281, Organization: "Quad9 Foundation"}}, maxMindCountries)
	f.at(t, "2026-12-02 00:30:00")
	m.CheckNow(ctx)
	if got := m.ASName(19281); got != "Quad9 Foundation" {
		t.Errorf("ASName after the release = %q", got)
	}
	checkGeoStatus(t, m, StateOK, "IP2Location LITE", "2026-11-30")
	if got := geoFiles(t, f.dir); !slices.Equal(got, []string{"ip2location-lite-asn-2026-11-30.mmdb", "ip2location-lite-db1-2026-11-30.mmdb"}) {
		t.Errorf("stored files after the release = %v", got)
	}
	geo.takeRequests()
	f.at(t, "2026-12-15 12:00:00")
	m.CheckNow(ctx)
	if got := geo.takeRequests(); len(got) != 0 {
		t.Errorf("requests with the newest release = %v", got)
	}

	// After a restart, the stored files are loaded.
	m2 := f.geoManager(t, geo, ip2locCfg)
	if m2.LookupAS(quad9) != 19281 || m2.LookupCountry(quad9) != "DE" {
		t.Error("stored IP2Location data was not loaded")
	}
}

func TestIP2LocationRejectedToken(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	geo.publishIP2Location(t, "2026-10-31", maxMindASes, maxMindCountries)
	m := f.geoManager(t, geo, GeoConfig{Source: SourceIP2Location, IP2LocationToken: "wrongtoken"})
	m.CheckNow(context.Background())

	st := statusOf(t, m, DatasetASN)
	if st.State != StateRejected || st.Loaded || st.Message != "IP2Location did not accept the download token" {
		t.Errorf("status = %+v", st)
	}
	geo.takeRequests()
	// A rejected token is not tried again for hours.
	f.clock.Advance(2 * time.Hour)
	m.CheckNow(context.Background())
	if got := geo.takeRequests(); len(got) != 0 {
		t.Errorf("retried a rejected token after 2 hours: %v", got)
	}
}

func TestIP2LocationDownloadLimit(t *testing.T) {
	f := newFixture(t)
	geo := newFakeGeoServer(t)
	geo.publishIP2Location(t, "2026-10-31", maxMindASes, maxMindCountries)
	geo.setIP2LocationReply("THIS FILE CAN ONLY BE DOWNLOADED 5 TIMES PER HOUR")
	m := f.geoManager(t, geo, ip2locCfg)
	m.CheckNow(context.Background())

	st := statusOf(t, m, DatasetCountry)
	if st.State != StateError || !strings.Contains(st.Message, "download limit was reached") ||
		!strings.Contains(st.Message, "5 TIMES PER HOUR") || strings.Contains(st.Message, testToken) {
		t.Errorf("status = %+v", st)
	}
	geo.takeRequests()

	// Though nothing is loaded, a failure is not retried within the hour,
	// as for other sources, but after hours.
	f.clock.Advance(2 * time.Hour)
	m.CheckNow(context.Background())
	if got := geo.takeRequests(); len(got) != 0 {
		t.Errorf("retried after 2 hours: %v", got)
	}
	geo.setIP2LocationReply("")
	f.clock.Advance(5 * time.Hour)
	m.CheckNow(context.Background())
	if got := geo.takeRequests(); !slices.Equal(got, ip2locationDownloads) {
		t.Errorf("requests of the retry = %v", got)
	}
	checkGeoStatus(t, m, StateOK, "IP2Location LITE", "2026-10-31")
}

func TestIP2LocationReplies(t *testing.T) {
	tests := []struct {
		body     string
		rejected bool
		want     string
	}{
		{"NO PERMISSION", true, "did not accept the download token"},
		{"Download limit exceeded", false, "download limit was reached"},
		{"INVALID DATABASE CODE", false, `IP2Location replied "INVALID DATABASE CODE"`},
		{"<html><body>Sorry</body></html>", false, "not a ZIP file"},
	}
	for _, tt := range tests {
		err := ip2locationReply("https://example.com/download?file=DB1LITEMMDB", []byte(tt.body))
		if err == nil || !strings.Contains(err.Error(), tt.want) || (classify(err) == StateRejected) != tt.rejected {
			t.Errorf("ip2locationReply(%q) = %v", tt.body, err)
		}
	}

	if _, err := mmdbFromZip(zipFile(t, map[string][]byte{"README_LITE.TXT": []byte("x")}), "u"); err == nil ||
		!strings.Contains(err.Error(), "no .mmdb file") {
		t.Errorf("mmdbFromZip without a database = %v", err)
	}
}

func TestIP2LocationReleased(t *testing.T) {
	tests := map[string]string{
		"2026-12-01 23:59:59": "2026-11-16",
		"2026-12-02 00:00:00": "2026-12-02",
		"2026-12-15 12:00:00": "2026-12-02",
		"2026-12-16 00:00:00": "2026-12-16",
		"2026-12-31 23:00:00": "2026-12-16",
		"2027-01-01 08:00:00": "2026-12-16",
	}
	for now, want := range tests {
		tm, _ := time.Parse(time.DateTime, now)
		if got := ip2locationReleased(tm).Format(time.DateOnly); got != want {
			t.Errorf("ip2locationReleased(%s) = %s, want %s", now, got, want)
		}
	}
}
