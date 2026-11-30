package refdata

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/oschwald/maxminddb-golang/v2"
)

// geoKind says which kind of IP database a file holds.
type geoKind int

const (
	kindASN geoKind = iota
	kindCountry
)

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

// geoDB is a loaded AS or country database.
//
// When it loads, every distinct record is decoded once and indexed by its
// offset in the file: there are about 80,000 distinct AS records and 250
// country records. A lookup then walks the search tree and reads the
// index, without decoding or allocating.
type geoDB struct {
	kind    geoKind
	version string
	reader  *maxminddb.Reader

	// AS databases.
	asByOffset map[uintptr]uint32
	asNames    map[uint32]string

	// Country databases.
	countryByOffset map[uintptr]string
	countryNames    map[string]string // ISO code → English name
}

// openGeoDB parses and checks an MMDB file of the given kind. The reader
// keeps a reference to data, which must not be modified afterward.
func openGeoDB(kind geoKind, version string, data []byte) (*geoDB, error) {
	reader, err := maxminddb.OpenBytes(data)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := reader.Verify(); err != nil {
		return nil, fmt.Errorf("verify database: %w", err)
	}

	dbType := reader.Metadata.DatabaseType
	db := &geoDB{kind: kind, version: version, reader: reader}
	switch kind {
	case kindASN:
		if !strings.Contains(dbType, "ASN") {
			return nil, fmt.Errorf("database type %q is not an AS database", dbType)
		}
		err = db.indexAS()
	case kindCountry:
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
		code := strings.ToUpper(rec.Country.ISOCode)
		if len(code) != 2 {
			code = ""
		}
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
