// Package ingest prepares decoded flow records for storage.
package ingest

import (
	"math"
	"math/bits"
	"net/netip"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// GeoLookup finds the AS number and country of an address. It returns 0 and
// "" when they are unknown. *refdata.Manager implements it.
type GeoLookup interface {
	LookupAS(addr netip.Addr) uint32
	LookupCountry(addr netip.Addr) string
}

// Enricher adds facts that are true at the time of a flow: the AS number and
// country of each address, the service port, and traffic volume scaled by
// the sampling rate.
// It does not add names; those are resolved when a report runs.
//
// An Enricher is safe for concurrent use.
type Enricher struct {
	geo        GeoLookup
	knownPorts func(protocol uint8, port uint16) bool
}

// EnricherOption configures an Enricher.
type EnricherOption func(*Enricher)

// WithKnownPorts sets the predicate that tells whether a port is a
// registered service port for a protocol, which picks each record's service
// port (see flow.ServicePort). Without it, the service port is the lower of
// the two ports. The predicate must be safe for concurrent use.
func WithKnownPorts(known func(protocol uint8, port uint16) bool) EnricherOption {
	return func(e *Enricher) { e.knownPorts = known }
}

// NewEnricher returns an Enricher that looks up addresses in geo. A nil geo
// leaves AS numbers and countries unknown.
func NewEnricher(geo GeoLookup, opts ...EnricherOption) *Enricher {
	e := &Enricher{geo: geo}
	for _, o := range opts {
		o(e)
	}
	return e
}

// Enrich updates a batch of records in place. Call it exactly once per
// record: it scales volumes, so a second call would scale them again.
//
// For each record it:
//   - sets SrcAS, DstAS, SrcCountry, and DstCountry from the source and
//     destination addresses (0 and "" when unknown, for example for private
//     addresses or while the reference data is not loaded);
//   - sets ServicePort with flow.ServicePort;
//   - multiplies Bytes and Packets by SamplingRate when it is greater than
//     1, so stored volumes estimate the real traffic (saturating at the
//     largest uint64 instead of overflowing);
//   - sets a SamplingRate of 0 to 1.
//
// Afterward, SamplingRate records the rate the volumes were scaled by (1 for
// unsampled traffic); it is kept so reports can show that data was sampled.
func (e *Enricher) Enrich(records []flow.Record) {
	for i := range records {
		r := &records[i]
		if e.geo != nil {
			r.SrcAS = e.geo.LookupAS(r.SrcAddr)
			r.DstAS = e.geo.LookupAS(r.DstAddr)
			r.SrcCountry = e.geo.LookupCountry(r.SrcAddr)
			r.DstCountry = e.geo.LookupCountry(r.DstAddr)
		} else {
			r.SrcAS, r.DstAS, r.SrcCountry, r.DstCountry = 0, 0, "", ""
		}
		r.ServicePort = flow.ServicePort(r.Protocol, r.SrcPort, r.DstPort, e.knownPorts)

		switch {
		case r.SamplingRate == 0:
			r.SamplingRate = 1
		case r.SamplingRate > 1:
			r.Bytes = scale(r.Bytes, r.SamplingRate)
			r.Packets = scale(r.Packets, r.SamplingRate)
		}
	}
}

// scale returns v*rate, or the largest uint64 if that overflows.
func scale(v uint64, rate uint32) uint64 {
	hi, lo := bits.Mul64(v, uint64(rate))
	if hi != 0 {
		return math.MaxUint64
	}
	return lo
}
