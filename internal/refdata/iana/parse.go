package iana

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Column names in IANA's CSV files.
const (
	colServiceName = "Service Name"
	colPortNumber  = "Port Number"
	colTransport   = "Transport Protocol"
	colDecimal     = "Decimal"
	colKeyword     = "Keyword"
	colProtocol    = "Protocol"
)

// byteOrderMark may start a CSV file's first line.
const byteOrderMark = "\ufeff"

// ServiceEntry is one row of the service-name registry: a name registered
// for a range of ports (usually a single port) on one transport protocol.
type ServiceEntry struct {
	Name      string
	Protocol  uint8
	FirstPort uint16
	LastPort  uint16
}

var transportNumbers = map[string]uint8{
	"tcp":  ProtocolTCP,
	"udp":  ProtocolUDP,
	"sctp": ProtocolSCTP,
}

var transportNames = map[uint8]string{
	ProtocolTCP:  "tcp",
	ProtocolUDP:  "udp",
	ProtocolSCTP: "sctp",
}

// ParseServices reads the service-name registry in IANA's CSV format
// (service-names-port-numbers.csv), or the reduced copy that WriteServices
// writes. It keeps named TCP, UDP, and SCTP entries and skips everything
// else, such as reserved and unassigned ports.
func ParseServices(r io.Reader) ([]ServiceEntry, error) {
	cr, cols, err := openCSV(r, colServiceName, colPortNumber, colTransport)
	if err != nil {
		return nil, fmt.Errorf("service registry: %w", err)
	}
	var entries []ServiceEntry
	for {
		row, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("service registry: %w", err)
		}
		name := field(row, cols[0])
		proto, ok := transportNumbers[strings.ToLower(field(row, cols[2]))]
		if name == "" || !ok {
			continue
		}
		first, last, err := parseRange(field(row, cols[1]), 16)
		if err != nil {
			continue
		}
		entries = append(entries, ServiceEntry{
			Name:      name,
			Protocol:  proto,
			FirstPort: uint16(first), //nolint:gosec // parseRange limits it to 16 bits.
			LastPort:  uint16(last),  //nolint:gosec // parseRange limits it to 16 bits.
		})
	}
	if len(entries) == 0 {
		return nil, errors.New("service registry: no entries")
	}
	return entries, nil
}

// ParseProtocols reads the protocol-number registry in IANA's CSV format
// (protocol-numbers-1.csv), or the reduced copy that WriteProtocols writes.
// Entries without a keyword, such as unassigned ranges, are skipped, and a
// trailing " (deprecated)" is removed from keywords.
func ParseProtocols(r io.Reader) ([]Protocol, error) {
	cr, cols, err := openCSV(r, colDecimal, colKeyword, colProtocol)
	if err != nil {
		return nil, fmt.Errorf("protocol registry: %w", err)
	}
	var protocols []Protocol
	for {
		row, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("protocol registry: %w", err)
		}
		keyword := strings.TrimSpace(strings.TrimSuffix(field(row, cols[1]), "(deprecated)"))
		if keyword == "" {
			continue
		}
		first, last, err := parseRange(field(row, cols[0]), 8)
		if err != nil || first != last {
			continue
		}
		protocols = append(protocols, Protocol{
			Number:      uint8(first), //nolint:gosec // parseRange limits it to 8 bits.
			Keyword:     keyword,
			Description: strings.Join(strings.Fields(field(row, cols[2])), " "),
		})
	}
	if len(protocols) == 0 {
		return nil, errors.New("protocol registry: no entries")
	}
	return protocols, nil
}

// openCSV prepares a CSV reader and finds the named columns in its header.
func openCSV(r io.Reader, columns ...string) (*csv.Reader, []int, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true
	header, err := cr.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("read header: %w", err)
	}
	header = slices.Clone(header)
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], byteOrderMark)
	}
	idx := make([]int, len(columns))
	for i, name := range columns {
		idx[i] = slices.Index(header, name)
		if idx[i] < 0 {
			return nil, nil, fmt.Errorf("missing column %q", name)
		}
	}
	return cr, idx, nil
}

// field returns column i of row, or "" if the row is too short.
func field(row []string, i int) string {
	if i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

// parseRange parses "443" or "6000-6063". Both ends must fit in bitSize
// bits.
func parseRange(s string, bitSize int) (first, last uint64, err error) {
	lo, hi, isRange := strings.Cut(s, "-")
	first, err = strconv.ParseUint(lo, 10, bitSize)
	if err != nil {
		return 0, 0, err
	}
	last = first
	if isRange {
		last, err = strconv.ParseUint(hi, 10, bitSize)
		if err != nil {
			return 0, 0, err
		}
	}
	if first > last {
		return 0, 0, fmt.Errorf("range %q is reversed", s)
	}
	return first, last, nil
}

// WriteServices writes service entries as a reduced CSV file that
// ParseServices reads back: only the name, port, and protocol columns.
func WriteServices(w io.Writer, entries []ServiceEntry) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{colServiceName, colPortNumber, colTransport})
	for _, e := range entries {
		port := strconv.Itoa(int(e.FirstPort))
		if e.LastPort != e.FirstPort {
			port += "-" + strconv.Itoa(int(e.LastPort))
		}
		_ = cw.Write([]string{e.Name, port, transportNames[e.Protocol]})
	}
	cw.Flush()
	return cw.Error()
}

// WriteProtocols writes protocol entries as a reduced CSV file that
// ParseProtocols reads back.
func WriteProtocols(w io.Writer, protocols []Protocol) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{colDecimal, colKeyword, colProtocol})
	for _, p := range protocols {
		_ = cw.Write([]string{strconv.Itoa(int(p.Number)), p.Keyword, p.Description})
	}
	cw.Flush()
	return cw.Error()
}
