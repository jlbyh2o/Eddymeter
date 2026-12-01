package refdata

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// recordFormat says how the records of an IP database are laid out.
type recordFormat int

const (
	// formatMaxMind is the layout of MaxMind's GeoLite2 ASN and Country
	// databases, which DB-IP Lite copies: one file per kind of data.
	formatMaxMind recordFormat = iota
	// formatIPinfo is the layout of IPinfo Lite, one file that holds both
	// the AS and the country of each network.
	formatIPinfo
)

// geoContent says which data a file provides.
type geoContent struct {
	asn     bool
	country bool
}

// asRecord is the data of one record in an AS database. DB-IP Lite uses the
// same field names as MaxMind GeoLite2 ASN.
type asRecord struct {
	Number       uint32 `maxminddb:"autonomous_system_number"`
	Organization string `maxminddb:"autonomous_system_organization"`
}

// countryRecord is the data of one record in a country database.
type countryRecord struct {
	Country struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"country"`
}

// ipinfoRecord is the data of one record in IPinfo Lite. The AS number is
// text, such as "AS13335", and is missing for networks without one.
type ipinfoRecord struct {
	ASN         string `maxminddb:"asn"`
	ASName      string `maxminddb:"as_name"`
	CountryCode string `maxminddb:"country_code"`
	Country     string `maxminddb:"country"`
}

// geoDB is a loaded AS or country database, or both in one file.
//
// When it loads, every distinct record is decoded once and indexed by its
// offset in the file: there are about 80,000 distinct AS records and 250
// country records. A lookup then walks the search tree and reads the
// index, without decoding or allocating.
type geoDB struct {
	content geoContent
	version string
	reader  *maxminddb.Reader
	// source and file identify where the data came from: a source ID and
	// the stored file prefix. They are set when the database is installed.
	source string
	file   string

	// AS data.
	asByOffset map[uintptr]uint32
	asNames    map[uint32]string

	// Country data.
	countryByOffset map[uintptr]string
	countryNames    map[string]string // ISO code → English name
}

// openGeoDB parses and checks an MMDB file in the given format. The reader
// keeps a reference to data, which must not be modified afterward.
func openGeoDB(format recordFormat, content geoContent, version string, data []byte) (*geoDB, error) {
	reader, err := maxminddb.OpenBytes(data)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := reader.Verify(); err != nil {
		return nil, fmt.Errorf("verify database: %w", err)
	}

	dbType := reader.Metadata.DatabaseType
	db := &geoDB{content: content, version: version, reader: reader}
	switch {
	case format == formatIPinfo:
		err = db.indexIPinfo()
	case content.asn:
		if !strings.Contains(dbType, "ASN") {
			return nil, fmt.Errorf("database type %q is not an AS database", dbType)
		}
		err = db.indexAS()
	default:
		if !strings.Contains(dbType, "Country") {
			return nil, fmt.Errorf("database type %q is not a country database", dbType)
		}
		err = db.indexCountries()
	}
	if err != nil {
		return nil, err
	}
	return db, nil
}

// buildDate returns the day the database was built, from its metadata, as
// YYYY-MM-DD, or "" if the metadata has no build time.
func (db *geoDB) buildDate() string {
	epoch := db.reader.Metadata.BuildEpoch
	if epoch == 0 || epoch > math.MaxInt64 {
		return ""
	}
	return time.Unix(int64(epoch), 0).UTC().Format(time.DateOnly)
}

func (db *geoDB) indexAS() error {
	db.asByOffset = make(map[uintptr]uint32)
	db.asNames = make(map[uint32]string)
	for res := range db.reader.Networks() {
		if err := res.Err(); err != nil {
			return fmt.Errorf("read database: %w", err)
		}
		off := res.Offset()
		if _, seen := db.asByOffset[off]; seen {
			continue
		}
		var rec asRecord
		if err := res.Decode(&rec); err != nil {
			return fmt.Errorf("decode AS record: %w", err)
		}
		db.asByOffset[off] = rec.Number
		if rec.Number != 0 && rec.Organization != "" {
			if _, named := db.asNames[rec.Number]; !named {
				db.asNames[rec.Number] = rec.Organization
			}
		}
	}
	if len(db.asNames) == 0 {
		return errors.New("database has no AS records")
	}
	return nil
}

func (db *geoDB) indexCountries() error {
	db.countryByOffset = make(map[uintptr]string)
	db.countryNames = make(map[string]string)
	for res := range db.reader.Networks() {
		if err := res.Err(); err != nil {
			return fmt.Errorf("read database: %w", err)
		}
		off := res.Offset()
		if _, seen := db.countryByOffset[off]; seen {
			continue
		}
		var rec countryRecord
		if err := res.Decode(&rec); err != nil {
			return fmt.Errorf("decode country record: %w", err)
		}
		code := countryCode(rec.Country.ISOCode)
		db.countryByOffset[off] = code
		if code != "" {
			if name := rec.Country.Names["en"]; name != "" {
				db.countryNames[code] = name
			} else if _, ok := db.countryNames[code]; !ok {
				db.countryNames[code] = code
			}
		}
	}
	if len(db.countryNames) == 0 {
		return errors.New("database has no country records")
	}
	return nil
}

// indexIPinfo indexes an IPinfo Lite file, which holds both kinds of data.
func (db *geoDB) indexIPinfo() error {
	db.asByOffset = make(map[uintptr]uint32)
	db.asNames = make(map[uint32]string)
	db.countryByOffset = make(map[uintptr]string)
	db.countryNames = make(map[string]string)
	for res := range db.reader.Networks() {
		if err := res.Err(); err != nil {
			return fmt.Errorf("read database: %w", err)
		}
		off := res.Offset()
		if _, seen := db.asByOffset[off]; seen {
			continue
		}
		var rec ipinfoRecord
		if err := res.Decode(&rec); err != nil {
			return fmt.Errorf("decode record: %w", err)
		}
		number := parseASN(rec.ASN)
		db.asByOffset[off] = number
		if number != 0 && rec.ASName != "" {
			if _, named := db.asNames[number]; !named {
				db.asNames[number] = rec.ASName
			}
		}
		code := countryCode(rec.CountryCode)
		db.countryByOffset[off] = code
		if code != "" {
			if rec.Country != "" {
				db.countryNames[code] = rec.Country
			} else if _, ok := db.countryNames[code]; !ok {
				db.countryNames[code] = code
			}
		}
	}
	switch {
	case len(db.asNames) == 0:
		return errors.New("database has no AS records")
	case len(db.countryNames) == 0:
		return errors.New("database has no country records")
	}
	return nil
}

// parseASN parses an AS number written as "AS13335" or "13335", and
// returns 0 if it is empty or not valid.
func parseASN(s string) uint32 {
	s = strings.TrimSpace(s)
	if len(s) > 2 && strings.EqualFold(s[:2], "AS") {
		s = s[2:]
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

// countryCode returns an upper-case ISO 3166-1 alpha-2 code, or "" if code
// is not two letters.
func countryCode(code string) string {
	code = strings.ToUpper(code)
	if len(code) != 2 {
		return ""
	}
	return code
}

// lookupAS returns the AS number of addr, or 0 if unknown.
func (db *geoDB) lookupAS(addr netip.Addr) uint32 {
	res, ok := db.lookup(addr)
	if !ok {
		return 0
	}
	return db.asByOffset[res]
}

// lookupCountry returns the ISO country code of addr, or "" if unknown.
func (db *geoDB) lookupCountry(addr netip.Addr) string {
	res, ok := db.lookup(addr)
	if !ok {
		return ""
	}
	return db.countryByOffset[res]
}

func (db *geoDB) lookup(addr netip.Addr) (uintptr, bool) {
	addr = addr.Unmap()
	if !isPublic(addr) {
		return 0, false
	}
	res := db.reader.Lookup(addr)
	if !res.Found() {
		return 0, false
	}
	return res.Offset(), true
}

// isPublic reports whether addr can appear in an IP database. Private,
// loopback, link-local, multicast, and unspecified addresses never do, so
// they are skipped without searching.
func isPublic(addr netip.Addr) bool {
	return addr.IsValid() &&
		!addr.IsPrivate() &&
		!addr.IsLoopback() &&
		!addr.IsLinkLocalUnicast() &&
		!addr.IsMulticast() &&
		!addr.IsUnspecified()
}
