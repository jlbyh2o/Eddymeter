package ingest

import (
	"math"
	"net/netip"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

// The reference data manager is the GeoLookup used in production.
var _ GeoLookup = (*refdata.Manager)(nil)

// fakeGeo knows a few public addresses.
type fakeGeo struct {
	as      map[netip.Addr]uint32
	country map[netip.Addr]string
}

func (g fakeGeo) LookupAS(addr netip.Addr) uint32      { return g.as[addr.Unmap()] }
func (g fakeGeo) LookupCountry(addr netip.Addr) string { return g.country[addr.Unmap()] }

var (
	lan     = netip.MustParseAddr("192.168.88.10")
	lan6    = netip.MustParseAddr("fd00::10")
	public4 = netip.MustParseAddr("1.1.1.1")
	public6 = netip.MustParseAddr("2001:4860:4860::8888")
	unknown = netip.MustParseAddr("9.9.9.9")

	geo = fakeGeo{
		as:      map[netip.Addr]uint32{public4: 13335, public6: 15169},
		country: map[netip.Addr]string{public4: "AU", public6: "US"},
	}
)

func TestEnrichAddresses(t *testing.T) {
	records := []flow.Record{
		{SrcAddr: lan, DstAddr: public4},
		{SrcAddr: public6, DstAddr: lan6},
		{SrcAddr: netip.AddrFrom16(public4.As16()), DstAddr: unknown}, // IPv4-mapped source
		{}, // no addresses at all
	}
	NewEnricher(geo).Enrich(records)

	want := []struct {
		srcAS, dstAS           uint32
		srcCountry, dstCountry string
	}{
		{0, 13335, "", "AU"},
		{15169, 0, "US", ""},
		{13335, 0, "AU", ""},
		{0, 0, "", ""},
	}
	for i, w := range want {
		r := records[i]
		if r.SrcAS != w.srcAS || r.DstAS != w.dstAS || r.SrcCountry != w.srcCountry || r.DstCountry != w.dstCountry {
			t.Errorf("record %d: AS %d→%d, country %q→%q; want %d→%d, %q→%q",
				i, r.SrcAS, r.DstAS, r.SrcCountry, r.DstCountry, w.srcAS, w.dstAS, w.srcCountry, w.dstCountry)
		}
	}
}

func TestEnrichWithoutGeo(t *testing.T) {
	records := []flow.Record{{SrcAddr: public4, DstAddr: public6, SrcAS: 1, DstCountry: "US", Bytes: 10, Packets: 1}}
	NewEnricher(nil).Enrich(records)
	r := records[0]
	if r.SrcAS != 0 || r.DstCountry != "" || r.Bytes != 10 || r.SamplingRate != 1 {
		t.Errorf("record = %+v", r)
	}
}

func TestEnrichSampling(t *testing.T) {
	tests := []struct {
		name                  string
		bytes, packets        uint64
		rate                  uint32
		wantBytes, wantPacket uint64
		wantRate              uint32
	}{
		{"unset rate", 1500, 3, 0, 1500, 3, 1},
		{"unsampled", 1500, 3, 1, 1500, 3, 1},
		{"1 in 100", 1500, 3, 100, 150_000, 300, 100},
		{"1 in 4096", 64, 1, 4096, 262_144, 4096, 4096},
		{"zero volume", 0, 0, 1000, 0, 0, 1000},
		{"overflow saturates", math.MaxUint64 / 2, 2, 3, math.MaxUint64, 6, 3},
		{"largest rate", 1, 1, math.MaxUint32, math.MaxUint32, math.MaxUint32, math.MaxUint32},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records := []flow.Record{{Bytes: tt.bytes, Packets: tt.packets, SamplingRate: tt.rate}}
			NewEnricher(geo).Enrich(records)
			r := records[0]
			if r.Bytes != tt.wantBytes || r.Packets != tt.wantPacket || r.SamplingRate != tt.wantRate {
				t.Errorf("got bytes %d, packets %d, rate %d; want %d, %d, %d",
					r.Bytes, r.Packets, r.SamplingRate, tt.wantBytes, tt.wantPacket, tt.wantRate)
			}
		})
	}
}

func TestEnrichServicePort(t *testing.T) {
	reg := iana.Embedded()
	known := func(protocol uint8, port uint16) bool {
		_, ok := reg.Service(protocol, port)
		return ok
	}
	records := []flow.Record{
		{Protocol: 6, SrcPort: 52000, DstPort: 443},
		{Protocol: 6, SrcPort: 443, DstPort: 52000},
		{Protocol: 17, SrcPort: 61000, DstPort: 55000, ServicePort: 9}, // dynamic ports: neither registered
		{Protocol: 1, SrcPort: 0, DstPort: 771},
	}
	NewEnricher(geo, WithKnownPorts(known)).Enrich(records)
	for i, want := range []uint16{443, 443, 55000, 0} {
		if got := records[i].ServicePort; got != want {
			t.Errorf("record %d: ServicePort = %d, want %d", i, got, want)
		}
	}

	// Without a predicate, the lower port.
	records = []flow.Record{{Protocol: 6, SrcPort: 443, DstPort: 80}}
	NewEnricher(nil).Enrich(records)
	if records[0].ServicePort != 80 {
		t.Errorf("ServicePort = %d, want 80", records[0].ServicePort)
	}
}

func TestEnrichEmptyBatch(_ *testing.T) {
	NewEnricher(geo).Enrich(nil)
	NewEnricher(geo).Enrich([]flow.Record{})
}

func BenchmarkEnrich(b *testing.B) {
	batch := make([]flow.Record, 1000)
	for i := range batch {
		batch[i] = flow.Record{SrcAddr: lan, DstAddr: public4, Bytes: 1500, Packets: 1, SamplingRate: 1}
	}
	e := NewEnricher(geo)
	b.ReportAllocs()
	for b.Loop() {
		e.Enrich(batch)
	}
}
