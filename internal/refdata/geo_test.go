package refdata

import (
	"net/netip"
	"strings"
	"testing"
)

func TestGeoLookups(t *testing.T) {
	asDB, err := openGeoDB(formatMaxMind, geoContent{asn: true}, "2026-11", buildASDB(t, defaultAS))
	if err != nil {
		t.Fatalf("open AS database: %v", err)
	}
	countryDB, err := openGeoDB(formatMaxMind, geoContent{country: true}, "2026-11", buildCountryDB(t, defaultCountries))
	if err != nil {
		t.Fatalf("open country database: %v", err)
	}

	tests := []struct {
		addr    string
		as      uint32
		country string
	}{
		{"1.1.1.1", 13335, "AU"},
		{"::ffff:1.1.1.1", 13335, "AU"}, // IPv4-mapped IPv6
		{"8.8.8.8", 15169, "US"},
		{"2606:4700::1111", 13335, ""},
		{"2001:4860:4860::8888", 15169, "US"},
		{"2a00:1450::1", 0, "IE"},
		{"9.9.9.9", 0, ""},      // not in the database
		{"10.1.2.3", 0, ""},     // private
		{"192.168.1.1", 0, ""},  // private
		{"fd00::1", 0, ""},      // unique local
		{"fe80::1", 0, ""},      // link-local
		{"127.0.0.1", 0, ""},    // loopback
		{"224.0.0.251", 0, ""},  // multicast
		{"0.0.0.0", 0, ""},      // unspecified
		{"ff02::1", 0, ""},      // multicast
		{"169.254.1.1", 0, ""},  // link-local
		{"2001:db8::1", 0, ""},  // documentation, not in the database
		{"100.64.0.1", 0, ""},   // shared address space, not in the database
		{"203.0.113.10", 0, ""}, // documentation, not in the database
		{"198.51.100.1", 0, ""}, // documentation, not in the database
		{"192.0.2.1", 0, ""},    // documentation, not in the database
		{"::1", 0, ""},          // loopback
		{"::", 0, ""},           // unspecified
		{"1.1.1.255", 13335, "AU"},
		{"1.1.2.0", 0, ""},
	}
	for _, tt := range tests {
		addr := netip.MustParseAddr(tt.addr)
		if got := asDB.lookupAS(addr); got != tt.as {
			t.Errorf("lookupAS(%s) = %d, want %d", tt.addr, got, tt.as)
		}
		if got := countryDB.lookupCountry(addr); got != tt.country {
			t.Errorf("lookupCountry(%s) = %q, want %q", tt.addr, got, tt.country)
		}
	}

	var zero netip.Addr
	if asDB.lookupAS(zero) != 0 || countryDB.lookupCountry(zero) != "" {
		t.Error("lookups of the zero address returned data")
	}

	if asDB.asNames[13335] != "Cloudflare, Inc." || len(asDB.asNames) != 2 {
		t.Errorf("asNames = %v", asDB.asNames)
	}
	if countryDB.countryNames["IE"] != "Ireland" || len(countryDB.countryNames) != 3 {
		t.Errorf("countryNames = %v", countryDB.countryNames)
	}
}

func TestOpenGeoDBRejectsBadFiles(t *testing.T) {
	asData := buildASDB(t, defaultAS)
	countryData := buildCountryDB(t, defaultCountries)

	tests := []struct {
		name   string
		format recordFormat
		kind   geoContent
		data   []byte
		want   string
	}{
		{"garbage", formatMaxMind, asKind, []byte("this is not a database"), "open database"},
		{"truncated", formatMaxMind, asKind, asData[:len(asData)/2], ""},
		{"country file as AS", formatMaxMind, asKind, countryData, "not an AS database"},
		{"AS file as country", formatMaxMind, countryKind, asData, "not a country database"},
		{"empty AS database", formatMaxMind, asKind, buildASDB(t, testAS{}), "no AS records"},
		{"empty country database", formatMaxMind, countryKind, buildCountryDB(t, testCountries{}), "no country records"},
		{"IPinfo without AS data", formatIPinfo, bothKinds, buildIPinfoDB(t, ipinfoRecords{"1.1.1.0/24": {Country: "AU"}}), "no AS records"},
		{"IPinfo without country data", formatIPinfo, bothKinds, buildIPinfoDB(t, ipinfoRecords{"1.1.1.0/24": {ASN: "AS13335", ASName: "Cloudflare, Inc."}}), "no country records"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := openGeoDB(tt.format, tt.kind, "2026-11", tt.data)
			if err == nil {
				t.Fatal("openGeoDB succeeded")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func BenchmarkLookupAS(b *testing.B) {
	db, err := openGeoDB(formatMaxMind, geoContent{asn: true}, "2026-11", buildASDB(b, defaultAS))
	if err != nil {
		b.Fatal(err)
	}
	addrs := []netip.Addr{
		netip.MustParseAddr("1.1.1.1"),
		netip.MustParseAddr("2001:4860:4860::8888"),
		netip.MustParseAddr("9.9.9.9"),
		netip.MustParseAddr("10.0.0.1"),
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		db.lookupAS(addrs[i%len(addrs)])
	}
}
