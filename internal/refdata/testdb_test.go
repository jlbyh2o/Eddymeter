package refdata

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net"
	"testing"
	"time"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

// testAS maps networks to AS numbers and names for a test AS database.
type testAS map[string]asRecord

// testCountries maps networks to ISO codes for a test country database.
type testCountries map[string]string

var defaultAS = testAS{
	"1.1.1.0/24":     {Number: 13335, Organization: "Cloudflare, Inc."},
	"2606:4700::/32": {Number: 13335, Organization: "Cloudflare, Inc."},
	"8.8.8.0/24":     {Number: 15169, Organization: "Google LLC"},
	"2001:4860::/32": {Number: 15169, Organization: "Google LLC"},
}

var defaultCountries = testCountries{
	"1.1.1.0/24":     "AU",
	"8.8.8.0/24":     "US",
	"2001:4860::/32": "US",
	"2a00:1450::/32": "IE",
}

var countryNames = map[string]string{"AU": "Australia", "US": "United States", "IE": "Ireland", "DE": "Germany"}

// Kinds of data in a test file.
var (
	asKind      = geoContent{asn: true}
	countryKind = geoContent{country: true}
	bothKinds   = geoContent{asn: true, country: true}
)

func newTree(t testing.TB, dbType string) *mmdbwriter.Tree {
	t.Helper()
	return newTreeBuilt(t, dbType, time.Time{})
}

// newTreeBuilt returns a tree whose metadata says it was built at built,
// or now if built is zero.
func newTreeBuilt(t testing.TB, dbType string, built time.Time) *mmdbwriter.Tree {
	t.Helper()
	var epoch int64
	if !built.IsZero() {
		epoch = built.Unix()
	}
	tree, err := mmdbwriter.New(mmdbwriter.Options{
		BuildEpoch:   epoch,
		DatabaseType: dbType,
		Description:  map[string]string{"en": "Eddymeter test database"},
		RecordSize:   24,
		Languages:    []string{"en"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func insert(t testing.TB, tree *mmdbwriter.Tree, cidr string, value mmdbtype.DataType) {
	t.Helper()
	_, network, err := net.ParseCIDR(cidr)
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Insert(network, value); err != nil {
		t.Fatalf("insert %s: %v", cidr, err)
	}
}

func writeTree(t testing.TB, tree *mmdbwriter.Tree) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := tree.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// buildASDB returns an MMDB file shaped like DB-IP's ASN Lite database.
func buildASDB(t testing.TB, records testAS) []byte {
	t.Helper()
	return buildASDBType(t, "DBIP-ASN-Lite (compat=GeoLite2-ASN)", records)
}

// buildASDBType returns an AS database of the given type, such as
// "GeoLite2-ASN".
func buildASDBType(t testing.TB, dbType string, records testAS) []byte {
	t.Helper()
	tree := newTree(t, dbType)
	for cidr, rec := range records {
		insertAS(t, tree, cidr, rec)
	}
	return writeTree(t, tree)
}

// insertAS adds a GeoLite2-style AS record.
func insertAS(t testing.TB, tree *mmdbwriter.Tree, cidr string, rec asRecord) {
	t.Helper()
	insert(t, tree, cidr, mmdbtype.Map{
		"autonomous_system_number":       mmdbtype.Uint32(rec.Number),
		"autonomous_system_organization": mmdbtype.String(rec.Organization),
	})
}

// buildCountryDB returns an MMDB file shaped like DB-IP's Country Lite
// database.
func buildCountryDB(t testing.TB, records testCountries) []byte {
	t.Helper()
	return buildCountryDBType(t, "DBIP-Country-Lite", records)
}

// buildCountryDBType returns a country database of the given type, such as
// "GeoLite2-Country".
func buildCountryDBType(t testing.TB, dbType string, records testCountries) []byte {
	t.Helper()
	tree := newTree(t, dbType)
	for cidr, code := range records {
		insertCountry(t, tree, cidr, code)
	}
	return writeTree(t, tree)
}

// insertCountry adds a GeoLite2-style country record.
func insertCountry(t testing.TB, tree *mmdbwriter.Tree, cidr, code string) {
	t.Helper()
	insert(t, tree, cidr, mmdbtype.Map{
		"continent": mmdbtype.Map{"code": mmdbtype.String("XX")},
		"country": mmdbtype.Map{
			"iso_code":             mmdbtype.String(code),
			"is_in_european_union": mmdbtype.Bool(false),
			"names":                mmdbtype.Map{"en": mmdbtype.String(countryNames[code])},
		},
	})
}

func gzipBytes(t testing.TB, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ipinfoRecords maps networks to records for a test IPinfo Lite database.
type ipinfoRecords map[string]ipinfoRecord

var defaultIPinfo = ipinfoRecords{
	"1.1.1.0/24":     {ASN: "AS13335", ASName: "Cloudflare, Inc.", CountryCode: "AU", Country: "Australia"},
	"8.8.8.0/24":     {ASN: "AS15169", ASName: "Google LLC", CountryCode: "US", Country: "United States"},
	"2001:4860::/32": {ASN: "AS15169", ASName: "Google LLC", CountryCode: "US", Country: "United States"},
	"2a00:1450::/32": {CountryCode: "IE", Country: "Ireland"},
	"9.9.9.0/24":     {ASN: "AS19281", ASName: "Quad9", CountryCode: "CH", Country: "Switzerland"},
}

// buildIPinfoDB returns an MMDB file shaped like IPinfo's Lite database,
// built at noon UTC on the given day (YYYY-MM-DD), or today if day is "".
func buildIPinfoDB(t testing.TB, records ipinfoRecords, day ...string) []byte {
	t.Helper()
	var built time.Time
	if len(day) > 0 {
		d, err := time.Parse(time.DateOnly, day[0])
		if err != nil {
			t.Fatal(err)
		}
		built = d.Add(12 * time.Hour)
	}
	tree := newTreeBuilt(t, "ipinfo ipinfo_lite.mmdb", built)
	for cidr, rec := range records {
		m := mmdbtype.Map{"continent": mmdbtype.String("Oceania"), "continent_code": mmdbtype.String("OC")}
		if rec.ASN != "" {
			m["asn"] = mmdbtype.String(rec.ASN)
			m["as_name"] = mmdbtype.String(rec.ASName)
			m["as_domain"] = mmdbtype.String("example.com")
		}
		if rec.CountryCode != "" {
			m["country_code"] = mmdbtype.String(rec.CountryCode)
			m["country"] = mmdbtype.String(rec.Country)
		}
		insert(t, tree, cidr, m)
	}
	return writeTree(t, tree)
}

// tarGz returns a tar.gz archive laid out like a MaxMind download: the
// database in a directory named after the edition and build date.
func tarGz(t testing.TB, dir, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	files := []struct {
		name string
		body []byte
	}{
		{dir + "/COPYRIGHT.txt", []byte("test")},
		{dir + "/LICENSE.txt", []byte("test")},
		{dir + "/" + name, data},
	}
	if err := tw.WriteHeader(&tar.Header{Name: dir + "/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(f.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
