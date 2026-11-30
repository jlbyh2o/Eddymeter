package decode

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// This file builds sFlow v5 datagrams for tests, following
// https://sflow.org/sflow_version_5.txt.

var agentAddr = netip.MustParseAddr("192.0.2.200")

// xdrOpaque encodes variable-length opaque data: its length, then the data
// padded to a multiple of 4 bytes.
func xdrOpaque(b []byte) []byte {
	out := put(nil, uint32(len(b)), b)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	return out
}

// sflowStruct encodes a sample or record: its format, then its body as
// opaque data.
func sflowStruct(format uint32, body []byte) []byte {
	return put(nil, format, xdrOpaque(body))
}

// sflowDatagram builds a datagram from an IPv4 agent with the given samples.
func sflowDatagram(subAgent uint32, samples ...[]byte) []byte {
	b := put(nil, uint32(5), uint32(1), agentAddr, subAgent, uint32(77), uint32(123456), uint32(len(samples)))
	for _, s := range samples {
		b = append(b, s...)
	}
	return b
}

// flowSample builds a compact flow sample.
func flowSample(rate, input, output uint32, records ...[]byte) []byte {
	body := put(nil, uint32(1), uint32(3), rate, uint32(1000), uint32(0), input, output, uint32(len(records)))
	for _, r := range records {
		body = append(body, r...)
	}
	return sflowStruct(sflowFlowSample, body)
}

// expandedFlowSample builds an expanded flow sample.
func expandedFlowSample(rate, inFormat, inValue, outFormat, outValue uint32, records ...[]byte) []byte {
	body := put(nil, uint32(1), uint32(0), uint32(3), rate, uint32(1000), uint32(0),
		inFormat, inValue, outFormat, outValue, uint32(len(records)))
	for _, r := range records {
		body = append(body, r...)
	}
	return sflowStruct(sflowExpandedFlowSample, body)
}

// counterSample builds a counter sample with a generic interface counters
// record.
func counterSample() []byte {
	ifCounters := put(nil, uint32(3), uint32(6), uint64(1_000_000_000), uint32(1), uint32(3),
		uint64(1), uint32(1), uint32(1), uint32(1), uint32(0), uint32(0), uint32(0),
		uint64(1), uint32(1), uint32(1), uint32(1), uint32(0), uint32(0), uint32(0))
	body := put(nil, uint32(9), uint32(3), uint32(1), sflowStruct(1, ifCounters))
	return sflowStruct(2, body)
}

// rawHeader builds a raw packet header record.
func rawHeader(protocol, frameLen uint32, header []byte) []byte {
	return sflowStruct(sflowRawHeader, put(nil, protocol, frameLen, uint32(4), xdrOpaque(header)))
}

func extendedSwitch(srcVLAN, dstVLAN uint32) []byte {
	return sflowStruct(sflowExtendedSwitch, put(nil, srcVLAN, uint32(0), dstVLAN, uint32(0)))
}

// ethernetHeader builds an Ethernet header with optional 802.1Q tags.
func ethernetHeader(etherType uint16, vlans ...uint16) []byte {
	b := put(nil, dstMAC, srcMAC)
	for _, v := range vlans {
		b = put(b, uint16(etherTypeVLAN), v)
	}
	return put(b, etherType)
}

// ipv4Header builds a 20-byte IPv4 header.
func ipv4Header(protocol uint8, fragment uint16, src, dst netip.Addr) []byte {
	return put(nil, uint8(0x45), uint8(0), uint16(1500), uint16(1), fragment,
		uint8(64), protocol, uint16(0), src, dst)
}

// ipv6Header builds a 40-byte IPv6 header.
func ipv6Header(next uint8, src, dst netip.Addr) []byte {
	return put(nil, uint32(6<<28), uint16(1460), next, uint8(64), src, dst)
}

// tcpHeader builds a 20-byte TCP header.
func tcpHeader(src, dst uint16, flags uint8) []byte {
	return put(nil, src, dst, uint32(1), uint32(0), uint8(0x50), flags, uint16(65535), uint16(0), uint16(0))
}

func udpHeader(src, dst uint16) []byte {
	return put(nil, src, dst, uint16(8), uint16(0))
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestSFlowFlowSample(t *testing.T) {
	header := cat(ethernetHeader(etherTypeIPv4, 20), ipv4Header(6, 0, lanHost, server), tcpHeader(47002, 443, 0x18))
	packet := sflowDatagram(2,
		counterSample(),
		flowSample(512, 3, 7, rawHeader(sflowHeaderEthernet, 1514, header), extendedSwitch(20, 30)),
	)
	s := NewSession(exporterAddr, Limits{})
	records, res := decode(t, s, packet)
	if res.Version != SFlow || len(records) != 1 {
		t.Fatalf("version %v, %d records", res.Version, len(records))
	}
	want := flow.Record{
		TimeReceived:      received,
		FlowStart:         received,
		FlowEnd:           received,
		ExporterAddr:      exporterAddr,
		ObservationDomain: 2,
		InIf:              3,
		OutIf:             7,
		SrcAddr:           lanHost,
		DstAddr:           server,
		SrcPort:           47002,
		DstPort:           443,
		Protocol:          6,
		TCPFlags:          0x18,
		SrcVLAN:           20,
		DstVLAN:           30,
		SrcMAC:            [6]byte(srcMAC),
		DstMAC:            [6]byte(dstMAC),
		Bytes:             1514,
		Packets:           1,
		SamplingRate:      512,
	}
	if records[0] != want {
		t.Errorf("record =\n%+v\nwant\n%+v", records[0], want)
	}
}

func TestSFlowExpandedIPv6(t *testing.T) {
	// A hop-by-hop options header comes before UDP.
	hopByHop := put(nil, uint8(17), uint8(0), uint16(0), uint32(0))
	header := cat(ethernetHeader(etherTypeIPv6), ipv6Header(0, lanHost6, server6), hopByHop, udpHeader(5353, 53))
	packet := sflowDatagram(0, expandedFlowSample(1000, 0, 70000, 0, 2, rawHeader(sflowHeaderEthernet, 200, header)))
	records, _ := decode(t, NewSession(exporterAddr, Limits{}), packet)
	if len(records) != 1 {
		t.Fatalf("%d records", len(records))
	}
	r := records[0]
	if r.SrcAddr != lanHost6 || r.DstAddr != server6 || r.Protocol != 17 || r.SrcPort != 5353 || r.DstPort != 53 ||
		r.InIf != 70000 || r.OutIf != 2 || r.Bytes != 200 || r.Packets != 1 || r.SamplingRate != 1000 {
		t.Errorf("record = %+v", r)
	}
}

func TestSFlowHeaderProtocols(t *testing.T) {
	tests := []struct {
		name   string
		header []byte
		proto  uint32
		want   flow.Record
		noIP   bool
	}{
		{
			name:   "IPv4 header",
			proto:  sflowHeaderIPv4,
			header: cat(ipv4Header(17, 0, lanHost, server), udpHeader(1000, 2000)),
			want:   flow.Record{SrcAddr: lanHost, DstAddr: server, Protocol: 17, SrcPort: 1000, DstPort: 2000},
		},
		{
			name:   "IPv6 header",
			proto:  sflowHeaderIPv6,
			header: cat(ipv6Header(6, lanHost6, server6), tcpHeader(1, 2, 0x02)),
			want:   flow.Record{SrcAddr: lanHost6, DstAddr: server6, Protocol: 6, SrcPort: 1, DstPort: 2, TCPFlags: 0x02},
		},
		{
			name:   "QinQ keeps the outer VLAN",
			proto:  sflowHeaderEthernet,
			header: cat(ethernetHeader(etherTypeIPv4, 100, 200), ipv4Header(1, 0, lanHost, server)),
			want: flow.Record{SrcAddr: lanHost, DstAddr: server, Protocol: 1, SrcVLAN: 100,
				SrcMAC: [6]byte(srcMAC), DstMAC: [6]byte(dstMAC)},
		},
		{
			name:   "later fragment has no ports",
			proto:  sflowHeaderIPv4,
			header: cat(ipv4Header(17, 185, lanHost, server), udpHeader(1000, 2000)),
			want:   flow.Record{SrcAddr: lanHost, DstAddr: server, Protocol: 17},
		},
		{
			name:  "IPv6 later fragment",
			proto: sflowHeaderIPv6,
			header: cat(ipv6Header(ipProtoFragment, lanHost6, server6),
				put(nil, uint8(17), uint8(0), uint16(185<<3), uint32(1)), udpHeader(1, 2)),
			want: flow.Record{SrcAddr: lanHost6, DstAddr: server6, Protocol: 17},
		},
		{
			name:   "TCP header cut short",
			proto:  sflowHeaderIPv4,
			header: cat(ipv4Header(6, 0, lanHost, server), tcpHeader(80, 8080, 0x10)[:6]),
			want:   flow.Record{SrcAddr: lanHost, DstAddr: server, Protocol: 6, SrcPort: 80, DstPort: 8080},
		},
		{
			name:   "ARP",
			proto:  sflowHeaderEthernet,
			header: cat(ethernetHeader(0x0806), make([]byte, 28)),
			noIP:   true,
		},
		{
			name:   "IP header cut short",
			proto:  sflowHeaderEthernet,
			header: cat(ethernetHeader(etherTypeIPv4), ipv4Header(6, 0, lanHost, server)[:12]),
			noIP:   true,
		},
		{
			name:   "unknown header protocol",
			proto:  13, // MPLS
			header: make([]byte, 64),
			noIP:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			packet := sflowDatagram(0, flowSample(1, 1, 2, rawHeader(tt.proto, 100, tt.header)))
			records, _ := decode(t, NewSession(exporterAddr, Limits{}), packet)
			if tt.noIP {
				if len(records) != 0 {
					t.Errorf("got %+v, want no record", records)
				}
				return
			}
			if len(records) != 1 {
				t.Fatalf("%d records", len(records))
			}
			got := records[0]
			got.TimeReceived, got.FlowStart, got.FlowEnd, got.ExporterAddr = tt.want.TimeReceived, tt.want.FlowStart, tt.want.FlowEnd, tt.want.ExporterAddr
			got.InIf, got.OutIf, got.Bytes, got.Packets, got.SamplingRate = 0, 0, 0, 0, 0
			if got != tt.want {
				t.Errorf("record =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestSFlowDecodedRecords(t *testing.T) {
	// Agents that don't send the packet header can send its decoded fields.
	ipv4 := sflowStruct(sflowIPv4, put(nil, uint32(60), uint32(6), lanHost, server,
		uint32(1234), uint32(22), uint32(0x12), uint32(0)))
	eth := sflowStruct(sflowEthernet, put(nil, uint32(78), srcMAC, uint16(0), dstMAC, uint16(0), uint32(etherTypeIPv4)))
	ipv6 := sflowStruct(sflowIPv6, put(nil, uint32(80), uint32(17), lanHost6, server6,
		uint32(5000), uint32(53), uint32(0), uint32(0)))
	packet := sflowDatagram(0,
		flowSample(10, 1, 2, ipv4, eth),
		flowSample(10, 1, 2, ipv6),
	)
	records, _ := decode(t, NewSession(exporterAddr, Limits{}), packet)
	if len(records) != 2 {
		t.Fatalf("%d records", len(records))
	}
	r := records[0]
	if r.SrcAddr != lanHost || r.DstAddr != server || r.Protocol != 6 || r.SrcPort != 1234 || r.DstPort != 22 ||
		r.TCPFlags != 0x12 || r.SrcMAC != [6]byte(srcMAC) || r.DstMAC != [6]byte(dstMAC) || r.Bytes != 78 {
		t.Errorf("IPv4 record = %+v", r)
	}
	r = records[1]
	if r.SrcAddr != lanHost6 || r.DstAddr != server6 || r.Protocol != 17 || r.DstPort != 53 || r.Bytes != 80 {
		t.Errorf("IPv6 record = %+v", r)
	}
}

func TestSFlowInterfaces(t *testing.T) {
	header := cat(ipv4Header(17, 0, lanHost, server), udpHeader(1, 2))
	rec := rawHeader(sflowHeaderIPv4, 100, header)
	tests := []struct {
		name    string
		sample  []byte
		in, out uint32
	}{
		{"single", flowSample(1, 5, 6, rec), 5, 6},
		{"unknown input", flowSample(1, 0, 6, rec), 0, 6},
		{"internal", flowSample(1, sflowIfInternal, sflowIfInternal, rec), 0, 0},
		{"discarded", flowSample(1, 5, 1<<30|258, rec), 5, 0},
		{"multiple", flowSample(1, 5, 2<<30|7, rec), 5, 0},
		{"expanded large ifIndex", expandedFlowSample(1, 0, 1<<31, 0, 0x40000000, rec), 1 << 31, 0x40000000},
		{"expanded internal", expandedFlowSample(1, 0, sflowIfInternal, 0, 4, rec), 0, 4},
		{"expanded discarded", expandedFlowSample(1, 0, 4, sflowIfDiscard, 258, rec), 4, 0},
		{"expanded multiple", expandedFlowSample(1, 0, 4, sflowIfMultiple, 0, rec), 4, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records, _ := decode(t, NewSession(exporterAddr, Limits{}), sflowDatagram(0, tt.sample))
			if len(records) != 1 || records[0].InIf != tt.in || records[0].OutIf != tt.out {
				t.Errorf("records = %+v, want in %d out %d", records, tt.in, tt.out)
			}
		})
	}
}

func TestSFlowSkipsOtherStructures(t *testing.T) {
	header := cat(ipv4Header(17, 0, lanHost, server), udpHeader(1, 2))
	vendorRecord := sflowStruct(4300<<12|5, []byte{1, 2, 3})
	unknownRecord := sflowStruct(1999, []byte{1, 2, 3, 4})
	packet := sflowDatagram(0,
		counterSample(),
		sflowStruct(4300<<12|1, []byte{9, 9, 9, 9}), // enterprise sample
		sflowStruct(5, make([]byte, 24)),            // drop notification
		sflowStruct(99, nil),                        // a format defined later
		flowSample(8, 1, 2, vendorRecord, unknownRecord, rawHeader(sflowHeaderIPv4, 100, header)),
	)
	records, _ := decode(t, NewSession(exporterAddr, Limits{}), packet)
	if len(records) != 1 || records[0].SamplingRate != 8 {
		t.Errorf("records = %+v", records)
	}

	// A datagram of counter samples only decodes to nothing, without error.
	records, res := decode(t, NewSession(exporterAddr, Limits{}), sflowDatagram(0, counterSample(), counterSample()))
	if len(records) != 0 || res.Version != SFlow {
		t.Errorf("counter samples: %d records, version %v", len(records), res.Version)
	}
}

func TestSFlowAgentAddressTypes(t *testing.T) {
	sample := flowSample(1, 1, 2, rawHeader(sflowHeaderIPv4, 100, cat(ipv4Header(17, 0, lanHost, server), udpHeader(1, 2))))
	tests := []struct {
		name  string
		agent []byte
	}{
		{"IPv6", put(nil, uint32(2), netip.MustParseAddr("2001:db8::200"))},
		{"unknown", put(nil, uint32(0))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			packet := put(nil, uint32(5), tt.agent, uint32(0), uint32(1), uint32(1), uint32(1), sample)
			records, _ := decode(t, NewSession(exporterAddr, Limits{}), packet)
			if len(records) != 1 {
				t.Errorf("%d records", len(records))
			}
		})
	}
}

func TestSFlowMalformed(t *testing.T) {
	header := cat(ipv4Header(17, 0, lanHost, server), udpHeader(1, 2))
	good := sflowDatagram(0, flowSample(1, 1, 2, rawHeader(sflowHeaderIPv4, 100, header)))
	withWord := func(b []byte, off int, v uint32) []byte {
		b = append([]byte(nil), b...)
		b[off], b[off+1], b[off+2], b[off+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
		return b
	}
	const samplesOff = 24 // after version, address type and address, sub-agent, sequence, uptime
	const firstSampleLenOff = samplesOff + 8
	const recordsCountOff = firstSampleLenOff + 4 + 28
	tests := []struct {
		name        string
		packet      []byte
		unsupported bool
	}{
		{"sFlow v4", withWord(good, 0, 4), true},
		{"short header", good[:20], false},
		{"unknown agent address type", withWord(good, 4, 3), false},
		{"sample count beyond datagram", withWord(good, samplesOff, 1000), false},
		{"huge sample count", withWord(good, samplesOff, 0xffffffff), false},
		{"sample length beyond datagram", withWord(good, firstSampleLenOff, 4000), false},
		{"truncated sample", good[:len(good)-8], false},
		{"huge record count", withWord(good, recordsCountOff, 0xffffffff), false},
		{"record length beyond sample", withWord(good, recordsCountOff+8, 400), false},
		{"short flow sample", sflowDatagram(0, sflowStruct(sflowFlowSample, make([]byte, 12))), false},
		{"short expanded flow sample", sflowDatagram(0, sflowStruct(sflowExpandedFlowSample, make([]byte, 40))), false},
		{"short raw header record", sflowDatagram(0, flowSample(1, 1, 2, sflowStruct(sflowRawHeader, make([]byte, 8)))), false},
		{"raw header longer than its record", sflowDatagram(0, flowSample(1, 1, 2,
			sflowStruct(sflowRawHeader, put(nil, uint32(1), uint32(100), uint32(0), uint32(64), make([]byte, 8))))), false},
		{"short Ethernet record", sflowDatagram(0, flowSample(1, 1, 2, sflowStruct(sflowEthernet, make([]byte, 12)))), false},
		{"short IPv6 record", sflowDatagram(0, flowSample(1, 1, 2, sflowStruct(sflowIPv6, make([]byte, 30)))), false},
		{"short switch record", sflowDatagram(0, flowSample(1, 1, 2, sflowStruct(sflowExtendedSwitch, make([]byte, 8)))), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewSession(exporterAddr, Limits{})
			dst := []flow.Record{{Bytes: 1}}
			out, res, err := s.Decode(dst, tt.packet, received)
			if err == nil {
				t.Fatalf("no error; %d records", len(out)-1)
			}
			if got := errors.Is(err, ErrUnsupported); got != tt.unsupported {
				t.Errorf("errors.Is(ErrUnsupported) = %v for %v", got, err)
			}
			if !tt.unsupported && !errors.Is(err, ErrMalformed) {
				t.Errorf("error %v doesn't wrap ErrMalformed", err)
			}
			if len(out) != 1 || res.Records != 0 {
				t.Errorf("appended %d records", len(out)-1)
			}
		})
	}

	// A malformed sample after a good one loses the whole datagram, like
	// other malformed packets.
	bad := sflowDatagram(0, flowSample(1, 1, 2, rawHeader(sflowHeaderIPv4, 100, header)),
		sflowStruct(sflowFlowSample, make([]byte, 8)))
	if out, _, err := NewSession(exporterAddr, Limits{}).Decode(nil, bad, received); err == nil || len(out) != 0 {
		t.Errorf("Decode = %d records, %v", len(out), err)
	}
}
