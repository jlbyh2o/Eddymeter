package refdata

import (
	"bytes"
	"compress/gzip"
	"net"
	"testing"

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

func newTree(t testing.TB, dbType string) *mmdbwriter.Tree {
	t.Helper()
	tree, err := mmdbwriter.New(mmdbwriter.Options{
		DatabaseType: dbType,
		Description:  map[string]string{"en": "Flowalyzer test database"},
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
	tree := newTree(t, "DBIP-ASN-Lite (compat=GeoLite2-ASN)")
	for cidr, rec := range records {
		insert(t, tree, cidr, mmdbtype.Map{
			"autonomous_system_number":       mmdbtype.Uint32(rec.Number),
			"autonomous_system_organization": mmdbtype.String(rec.Organization),
		})
	}
	return writeTree(t, tree)
}

// buildCountryDB returns an MMDB file shaped like DB-IP's Country Lite
// database.
func buildCountryDB(t testing.TB, records testCountries) []byte {
	t.Helper()
	tree := newTree(t, "DBIP-Country-Lite")
	for cidr, code := range records {
		insert(t, tree, cidr, mmdbtype.Map{
			"continent": mmdbtype.Map{"code": mmdbtype.String("XX")},
			"country": mmdbtype.Map{
				"iso_code":             mmdbtype.String(code),
				"is_in_european_union": mmdbtype.Bool(false),
				"names":                mmdbtype.Map{"en": mmdbtype.String(countryNames[code])},
			},
		})
	}
	return writeTree(t, tree)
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
