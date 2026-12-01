package decode

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/netsampler/goflow2/v2/decoders/netflow"

	"github.com/jlbyh2o/Eddymeter/internal/capture"
)

// captureTotals summarizes decoding a capture.
type captureTotals struct {
	exporters, records, errors, misses, dropped int
	ipv4, ipv4NAT, ipv6                         int
	natTemplates                                bool
}

// decodeCapture decodes packets with one session per exporter and checks
// that the records look sane.
func decodeCapture(t *testing.T, packets []capture.Packet) captureTotals {
	t.Helper()
	var tot captureTotals
	sessions := make(map[netip.Addr]*Session)
	for _, p := range packets {
		addr := p.Src.Addr().Unmap()
		s := sessions[addr]
		if s == nil {
			s = NewSession(addr, Limits{})
			sessions[addr] = s
		}
		out, res, err := s.Decode(nil, p.Payload, p.Time)
		if err != nil {
			tot.errors++
			t.Errorf("packet at %v: %v", p.Time, err)
		}
		tot.records += len(out)
		tot.misses += res.TemplateMisses
		tot.dropped += res.DroppedSets
		for _, r := range out {
			// Flows end before their export, and exporters report active
			// flows at least every 30 minutes by default.
			if r.FlowEnd.After(p.Time.Add(time.Minute)) || r.FlowStart.Before(p.Time.Add(-time.Hour)) {
				t.Errorf("record times %v - %v are far from the receive time %v", r.FlowStart, r.FlowEnd, p.Time)
			}
			if r.FlowEnd.Before(r.FlowStart) {
				t.Errorf("record ends at %v, before it starts at %v", r.FlowEnd, r.FlowStart)
			}
			if !r.SrcAddr.IsValid() || !r.DstAddr.IsValid() || r.Bytes == 0 {
				t.Errorf("record is missing addresses or bytes: %+v", r)
			}
			switch {
			case r.SrcAddr.Is4():
				tot.ipv4++
				if r.NATSrcAddr.IsValid() || r.NATDstAddr.IsValid() {
					tot.ipv4NAT++
				}
			case r.SrcAddr.Is6():
				tot.ipv6++
			}
		}
	}
	tot.exporters = len(sessions)
	for _, s := range sessions {
		tot.natTemplates = tot.natTemplates || hasNATTemplate(s)
	}
	return tot
}

// hasNATTemplate reports whether a session has an IPv4 template with
// post-NAT addresses.
func hasNATTemplate(s *Session) bool {
	for _, tmpl := range s.templates.templates {
		if tr, ok := tmpl.(netflow.TemplateRecord); ok {
			for _, f := range tr.Fields {
				if !f.PenProvided && (f.Type == iePostNATSourceIPv4Address || f.Type == iePostNATDestinationIPv4Addr) {
					return true
				}
			}
		}
	}
	return false
}

// TestCapture decodes a real capture of flow exports, such as one recorded
// with `flowreplay record`, when EDDYMETER_TEST_PCAP names the file.
func TestCapture(t *testing.T) {
	path := os.Getenv("EDDYMETER_TEST_PCAP")
	if path == "" {
		t.Skip("EDDYMETER_TEST_PCAP isn't set")
	}
	checkCapture(t, path)
}

// TestCaptureFixtures decodes the public captures in
// testdata/captures, one per device type that has one.
func TestCaptureFixtures(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("testdata", "captures", "*.pcap"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Skip("no capture fixtures yet")
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) { checkCapture(t, path) })
	}
}

// checkCapture decodes the capture at path and checks that it yields sane
// records, also when decoding starts after its first packet.
func checkCapture(t *testing.T, path string) {
	t.Helper()
	packets, _, err := capture.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(packets) < 2 {
		t.Fatal("the capture needs at least two UDP packets")
	}

	all := decodeCapture(t, packets)
	t.Logf("%d packets from %d exporters: %d records (%d IPv4, %d with post-NAT addresses; %d IPv6), "+
		"%d decode errors, %d template misses, %d dropped sets",
		len(packets), all.exporters, all.records, all.ipv4, all.ipv4NAT, all.ipv6, all.errors, all.misses, all.dropped)
	if all.records == 0 {
		t.Error("no records")
	}
	if all.natTemplates && all.ipv4NAT == 0 {
		t.Error("the exporter's templates have post-NAT fields, but no IPv4 record has post-NAT addresses")
	}

	// Starting after the first packet, as after a collector restart, data
	// may arrive before its template. It should wait and decode, not drop.
	late := decodeCapture(t, packets[1:])
	t.Logf("starting at the second packet: %d records, %d template misses, %d dropped sets",
		late.records, late.misses, late.dropped)
	if late.dropped > 0 {
		t.Errorf("%d data sets were dropped waiting for their template", late.dropped)
	}
}
