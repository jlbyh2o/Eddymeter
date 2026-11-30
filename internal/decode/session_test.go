package decode

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

var (
	exporterAddr = netip.MustParseAddr("192.0.2.1")
	lanHost      = netip.MustParseAddr("192.0.2.10")
	publicAddr   = netip.MustParseAddr("198.51.100.7")
	server       = netip.MustParseAddr("203.0.113.5")
	lanHost6     = netip.MustParseAddr("2001:db8:1::10")
	server6      = netip.MustParseAddr("2001:db8:2::5")

	srcMAC = []byte{0x02, 0, 0, 0, 0, 0x01}
	dstMAC = []byte{0x02, 0, 0, 0, 0, 0x02}

	// received is when test packets arrive; exportTime is a second earlier.
	received   = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	exportTime = received.Add(-time.Second)
)

// routerOSIPv4 is a template shaped like RouterOS's IPv4 template: uptime
// timestamps plus the system init time, and post-NAT fields.
var routerOSIPv4 = []field{
	{ieFlowStartSysUpTime, 4}, {ieFlowEndSysUpTime, 4}, {ieSystemInitTimeMilliseconds, 8},
	{iePacketDeltaCount, 8}, {ieOctetDeltaCount, 8},
	{ieSourceTransportPort, 2}, {ieDestinationTransportPort, 2},
	{ieIngressInterface, 4}, {ieEgressInterface, 4},
	{ieProtocolIdentifier, 1}, {ieTCPControlBits, 1},
	{ieSourceMacAddress, 6}, {ieDestinationMacAddress, 6},
	{ieSourceIPv4Address, 4}, {ieDestinationIPv4Address, 4},
	{iePostNATSourceIPv4Address, 4}, {iePostNATDestinationIPv4Addr, 4},
	{iePostNAPTSourceTransportPort, 2}, {iePostNAPTDestTransportPort, 2},
}

// systemInit is the exporter's boot time used with routerOSIPv4.
var systemInit = received.Add(-10 * 24 * time.Hour)

func routerOSIPv4Record(startUp, endUp uint32) []byte {
	return put(nil, startUp, endUp, uint64(systemInit.UnixMilli()),
		uint64(12), uint64(3400), uint16(47002), uint16(443),
		uint32(2), uint32(1), uint8(6), uint8(0x18), srcMAC, dstMAC,
		lanHost, server, publicAddr, server, uint16(40001), uint16(443))
}

func decode(t *testing.T, s *Session, packet []byte) ([]flow.Record, Result) {
	t.Helper()
	records, res, err := s.Decode(nil, packet, received)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if res.Records != len(records) {
		t.Errorf("Result.Records = %d, want %d", res.Records, len(records))
	}
	return records, res
}

func TestDetectVersion(t *testing.T) {
	tests := []struct {
		packet []byte
		want   Version
	}{
		{nil, VersionUnknown},
		{[]byte{0}, VersionUnknown},
		{[]byte{0, 5}, NetFlowV5},
		{[]byte{0, 9, 0, 0}, NetFlowV9},
		{[]byte{0, 10, 0, 0}, IPFIX},
		{[]byte{0, 0, 0, 5, 0, 0, 0, 1}, SFlow},
		{[]byte{0, 0, 0, 7}, VersionUnknown},
		{[]byte{0, 1}, VersionUnknown},
	}
	for _, tt := range tests {
		if got := DetectVersion(tt.packet); got != tt.want {
			t.Errorf("DetectVersion(%x) = %v, want %v", tt.packet, got, tt.want)
		}
	}
	if got := IPFIX.String(); got != "IPFIX" {
		t.Errorf("IPFIX.String() = %q", got)
	}
	if got := Version(7).String(); got != "version 7" {
		t.Errorf("Version(7).String() = %q", got)
	}
}

func TestIPFIXRouterOSRecord(t *testing.T) {
	s := NewSession(exporterAddr, Limits{})
	startUp := uint32((10*24*time.Hour - 30*time.Second) / time.Millisecond) // 30 s ago
	packet := ipfixPacket(uint32(exportTime.Unix()), 0,
		ipfixTemplateSet(258, routerOSIPv4...),
		dataSet(258, routerOSIPv4Record(startUp, startUp+5000)))

	records, res := decode(t, s, packet)
	if res.Version != IPFIX || res.TemplateMisses != 0 {
		t.Errorf("Result = %+v", res)
	}
	if len(records) != 1 {
		t.Fatalf("got %d records, want 1", len(records))
	}
	want := flow.Record{
		TimeReceived: received,
		FlowStart:    systemInit.Add(time.Duration(startUp) * time.Millisecond),
		FlowEnd:      systemInit.Add(time.Duration(startUp+5000) * time.Millisecond),
		ExporterAddr: exporterAddr,
		InIf:         2,
		OutIf:        1,
		SrcAddr:      lanHost,
		DstAddr:      server,
		SrcPort:      47002,
		DstPort:      443,
		Protocol:     6,
		TCPFlags:     0x18,
		NATSrcAddr:   publicAddr,
		NATDstAddr:   server,
		NATSrcPort:   40001,
		NATDstPort:   443,
		SrcMAC:       [6]byte(srcMAC),
		DstMAC:       [6]byte(dstMAC),
		Bytes:        3400,
		Packets:      12,
	}
	if records[0] != want {
		t.Errorf("record =\n%+v\nwant\n%+v", records[0], want)
	}
	if s.Templates() != 1 || s.Exporter() != exporterAddr {
		t.Errorf("Templates() = %d, Exporter() = %v", s.Templates(), s.Exporter())
	}
}

func TestIPFIXIPv6AbsoluteTimes(t *testing.T) {
	fields := []field{
		{ieFlowStartMilliseconds, 8}, {ieFlowEndMilliseconds, 8},
		{ieSourceIPv6Address, 16}, {ieDestinationIPv6Address, 16},
		{ieVlanID, 2}, {iePostVlanID, 2},
		// Reduced-size encoding: 4-byte counters.
		{ieOctetDeltaCount, 4}, {iePacketDeltaCount, 4},
		// No incoming MACs, only the outgoing ones.
		{iePostSourceMacAddress, 6}, {iePostDestinationMacAddress, 6},
		{ieSamplingInterval, 4},
	}
	start := received.Add(-time.Minute)
	end := received.Add(-2 * time.Second)
	rec := put(nil, uint64(start.UnixMilli()), uint64(end.UnixMilli()), lanHost6, server6,
		uint16(10), uint16(0x1014), uint32(9000), uint32(6), srcMAC, dstMAC, uint32(64))

	s := NewSession(exporterAddr, Limits{})
	records, _ := decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 7,
		ipfixTemplateSet(300, fields...), dataSet(300, rec, rec)))
	if len(records) != 2 {
		t.Fatalf("got %d records, want 2", len(records))
	}
	r := records[1]
	if !r.FlowStart.Equal(start) || !r.FlowEnd.Equal(end) {
		t.Errorf("times = %v - %v, want %v - %v", r.FlowStart, r.FlowEnd, start, end)
	}
	if r.SrcAddr != lanHost6 || r.DstAddr != server6 || r.ObservationDomain != 7 {
		t.Errorf("addresses %v -> %v, domain %d", r.SrcAddr, r.DstAddr, r.ObservationDomain)
	}
	if r.SrcVLAN != 10 || r.DstVLAN != 20 {
		t.Errorf("VLANs = %d, %d, want 10, 20", r.SrcVLAN, r.DstVLAN)
	}
	if r.SrcMAC != [6]byte(srcMAC) || r.DstMAC != [6]byte(dstMAC) {
		t.Errorf("MACs = %x, %x", r.SrcMAC, r.DstMAC)
	}
	if r.Bytes != 9000 || r.Packets != 6 || r.SamplingRate != 64 {
		t.Errorf("bytes %d packets %d rate %d", r.Bytes, r.Packets, r.SamplingRate)
	}
	if r.NATSrcAddr.IsValid() || r.NATDstAddr.IsValid() {
		t.Errorf("NAT addresses should be absent, got %v, %v", r.NATSrcAddr, r.NATDstAddr)
	}
}

func TestIPFIXOtherTimeFields(t *testing.T) {
	ntp := func(t time.Time) uint64 {
		return uint64(t.Unix()+ntpEpochOffset)<<32 | uint64(t.Nanosecond())<<32/uint64(time.Second)
	}
	start := received.Add(-90 * time.Second)
	tests := []struct {
		name       string
		fields     []field
		record     []byte
		start, end time.Time
	}{
		{"seconds", []field{{ieFlowStartSeconds, 4}, {ieFlowEndSeconds, 4}},
			put(nil, uint32(start.Unix()), uint32(exportTime.Unix())), start, exportTime},
		{"microseconds", []field{{ieFlowStartMicroseconds, 8}, {ieFlowEndNanoseconds, 8}},
			put(nil, ntp(start.Add(500*time.Millisecond)), ntp(exportTime)), start.Add(500 * time.Millisecond), exportTime},
		{"deltas", []field{{ieFlowStartDeltaMicroseconds, 4}, {ieFlowEndDeltaMicroseconds, 4}},
			put(nil, uint32(89_000_000), uint32(0)), start, exportTime},
		{"end and duration", []field{{ieFlowEndMilliseconds, 8}, {ieFlowDurationMilliseconds, 4}},
			put(nil, uint64(exportTime.UnixMilli()), uint32(89_000)), start, exportTime},
		{"start and duration", []field{{ieFlowStartMilliseconds, 8}, {ieFlowDurationMicroseconds, 4}},
			put(nil, uint64(start.UnixMilli()), uint32(89_000_000)), start, exportTime},
		{"start only", []field{{ieFlowStartMilliseconds, 8}},
			put(nil, uint64(start.UnixMilli())), start, start},
		{"uptime without init time", []field{{ieFlowStartSysUpTime, 4}},
			put(nil, uint32(1000)), exportTime, exportTime},
		{"no times", []field{{ieProtocolIdentifier, 1}}, put(nil, uint8(17)), exportTime, exportTime},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewSession(exporterAddr, Limits{})
			records, _ := decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 0,
				ipfixTemplateSet(256, tt.fields...), dataSet(256, tt.record)))
			if len(records) != 1 {
				t.Fatalf("got %d records", len(records))
			}
			r := records[0]
			if !r.FlowStart.Equal(tt.start) || !r.FlowEnd.Equal(tt.end) {
				t.Errorf("times = %v - %v, want %v - %v", r.FlowStart, r.FlowEnd, tt.start, tt.end)
			}
			if r.FlowStart.Location() != time.UTC || r.FlowEnd.Location() != time.UTC {
				t.Error("times aren't UTC")
			}
		})
	}

	t.Run("no export time", func(t *testing.T) {
		s := NewSession(exporterAddr, Limits{})
		records, _ := decode(t, s, ipfixPacket(0, 0,
			ipfixTemplateSet(256, field{ieProtocolIdentifier, 1}), dataSet(256, put(nil, uint8(17)))))
		if len(records) != 1 || !records[0].FlowStart.Equal(received) || !records[0].FlowEnd.Equal(received) {
			t.Errorf("records = %+v, want times at the receive time", records)
		}
	})
}

func TestUptimeWraparound(t *testing.T) {
	// The exporter booted 60 days ago, so its 32-bit millisecond uptime has
	// wrapped once (after 49.7 days).
	boot := received.Add(-60 * 24 * time.Hour)
	flowStart := received.Add(-time.Minute)
	upAtStart := uint64(flowStart.Sub(boot).Milliseconds())
	pc := packetContext{exportTime: exportTime}
	got := pc.uptimeToTime(uint32(upAtStart&0xffffffff), boot)
	if !got.Equal(flowStart) {
		t.Errorf("IPFIX uptime after wraparound = %v, want %v", got, flowStart)
	}

	// NetFlow v9: the header uptime wrapped between the flow and the export.
	pc = packetContext{exportTime: exportTime, sysUptime: 1000, hasSysUptime: true}
	got = pc.uptimeToTime(0xffffffff-999, time.Time{})
	if want := exportTime.Add(-2 * time.Second); !got.Equal(want) {
		t.Errorf("v9 uptime across wraparound = %v, want %v", got, want)
	}
}

func TestTemplateBeforeData(t *testing.T) {
	s := NewSession(exporterAddr, Limits{})
	startUp := uint32(5000)
	data := dataSet(258, routerOSIPv4Record(startUp, startUp), routerOSIPv4Record(startUp, startUp))

	// Data first: nothing decodes yet.
	early := received.Add(-3 * time.Second)
	records, res, err := s.Decode(nil, ipfixPacket(uint32(exportTime.Unix()), 0, data), early)
	if err != nil || len(records) != 0 || res.TemplateMisses != 1 || s.Pending() != 1 {
		t.Fatalf("data before template: records %d, result %+v, pending %d, err %v", len(records), res, s.Pending(), err)
	}

	// A template for a different domain doesn't help.
	records, _ = decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 1, ipfixTemplateSet(258, routerOSIPv4...)))
	if len(records) != 0 || s.Pending() != 1 {
		t.Fatalf("other domain's template decoded %d records, pending %d", len(records), s.Pending())
	}

	// The template arrives: the waiting records decode with their own
	// receive time.
	records, res = decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 0, ipfixTemplateSet(258, routerOSIPv4...)))
	if len(records) != 2 || res.Records != 2 || s.Pending() != 0 {
		t.Fatalf("after template: %d records, result %+v, pending %d", len(records), res, s.Pending())
	}
	if !records[0].TimeReceived.Equal(early) || records[0].SrcAddr != lanHost {
		t.Errorf("recovered record = %+v", records[0])
	}

	// Data and then its template within one packet.
	s = NewSession(exporterAddr, Limits{})
	records, res = decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 0, data, ipfixTemplateSet(258, routerOSIPv4...)))
	if len(records) != 2 || res.TemplateMisses != 1 {
		t.Errorf("data then template in one packet: %d records, result %+v", len(records), res)
	}
}

func TestPendingLimits(t *testing.T) {
	s := NewSession(exporterAddr, Limits{MaxPendingSets: 2, MaxPendingAge: time.Minute})
	miss := ipfixPacket(uint32(exportTime.Unix()), 0, dataSet(258, routerOSIPv4Record(1, 1)))
	for i := range 3 {
		_, res, err := s.Decode(nil, miss, received)
		if err != nil {
			t.Fatal(err)
		}
		wantDropped := 0
		if i == 2 {
			wantDropped = 1
		}
		if res.DroppedSets != wantDropped {
			t.Errorf("packet %d: DroppedSets = %d, want %d", i, res.DroppedSets, wantDropped)
		}
	}
	if s.Pending() != 2 {
		t.Errorf("Pending() = %d, want 2", s.Pending())
	}
	if n := s.Expire(received.Add(30 * time.Second)); n != 0 {
		t.Errorf("Expire too early dropped %d", n)
	}
	if n := s.Expire(received.Add(2 * time.Minute)); n != 2 || s.Pending() != 0 {
		t.Errorf("Expire dropped %d, pending %d", n, s.Pending())
	}

	// A set larger than the byte limit is dropped right away.
	s = NewSession(exporterAddr, Limits{MaxPendingBytes: 16})
	_, res, err := s.Decode(nil, miss, received)
	if err != nil || res.DroppedSets != 1 || s.Pending() != 0 {
		t.Errorf("oversized set: result %+v, pending %d, err %v", res, s.Pending(), err)
	}
}

func TestObservationDomains(t *testing.T) {
	s := NewSession(exporterAddr, Limits{})
	// Template 256 means different things in domains 1 and 2.
	t1 := ipfixTemplateSet(256, field{ieSourceIPv4Address, 4}, field{ieOctetDeltaCount, 8})
	t2 := ipfixTemplateSet(256, field{ieOctetDeltaCount, 4}, field{ieSourceIPv6Address, 16})
	decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 1, t1))
	decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 2, t2))

	r1, _ := decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 1, dataSet(256, put(nil, lanHost, uint64(100)))))
	r2, _ := decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 2, dataSet(256, put(nil, uint32(200), lanHost6))))
	if len(r1) != 1 || r1[0].SrcAddr != lanHost || r1[0].Bytes != 100 || r1[0].ObservationDomain != 1 {
		t.Errorf("domain 1 record = %+v", r1)
	}
	if len(r2) != 1 || r2[0].SrcAddr != lanHost6 || r2[0].Bytes != 200 || r2[0].ObservationDomain != 2 {
		t.Errorf("domain 2 record = %+v", r2)
	}

	// NetFlow v9 and IPFIX templates don't mix even with the same IDs.
	_, res := decode(t, s, v9Packet(1000, uint32(exportTime.Unix()), 1, dataSet(256, put(nil, lanHost, uint64(100)))))
	if res.TemplateMisses != 1 {
		t.Errorf("v9 data used an IPFIX template: %+v", res)
	}
}

func TestTemplateRefreshAndWithdrawal(t *testing.T) {
	s := NewSession(exporterAddr, Limits{})
	pkt := func(sets ...[]byte) []byte { return ipfixPacket(uint32(exportTime.Unix()), 0, sets...) }

	decode(t, s, pkt(ipfixTemplateSet(256, field{ieSourceTransportPort, 2})))
	r, _ := decode(t, s, pkt(dataSet(256, put(nil, uint16(53)))))
	if len(r) != 1 || r[0].SrcPort != 53 {
		t.Fatalf("records = %+v", r)
	}

	// The exporter redefines template 256.
	decode(t, s, pkt(ipfixTemplateSet(256, field{ieDestinationTransportPort, 2}, field{ieProtocolIdentifier, 1})))
	r, _ = decode(t, s, pkt(dataSet(256, put(nil, uint16(443), uint8(6)))))
	if len(r) != 1 || r[0].SrcPort != 0 || r[0].DstPort != 443 || r[0].Protocol != 6 {
		t.Fatalf("after redefinition: %+v", r)
	}

	// Withdrawing it makes later data a template miss.
	decode(t, s, pkt(set(2, put(nil, uint16(256), uint16(0)))))
	_, res := decode(t, s, pkt(dataSet(256, put(nil, uint16(443), uint8(6)))))
	if res.TemplateMisses != 1 || s.Templates() != 0 {
		t.Errorf("after withdrawal: result %+v, templates %d", res, s.Templates())
	}

	// Withdrawing all templates of a domain.
	decode(t, s, pkt(ipfixTemplateSet(256, field{ieSourceTransportPort, 2})))
	decode(t, s, pkt(ipfixTemplateSet(257, field{ieSourceTransportPort, 2})))
	decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 9, ipfixTemplateSet(256, field{ieSourceTransportPort, 2})))
	decode(t, s, pkt(set(2, put(nil, uint16(2), uint16(0)))))
	if s.Templates() != 1 {
		t.Errorf("after withdrawing all of domain 0: %d templates, want 1", s.Templates())
	}
}

func TestNetFlowV9(t *testing.T) {
	const sysUptime = 3_600_000 // one hour
	fields := []field{
		{ieFlowStartSysUpTime, 4}, {ieFlowEndSysUpTime, 4},
		{ieSourceIPv4Address, 4}, {ieDestinationIPv4Address, 4},
		{ieIngressInterface, 2}, {ieEgressInterface, 2},
		{ieOctetDeltaCount, 4}, {iePacketDeltaCount, 4},
		{ieSourceTransportPort, 2}, {ieDestinationTransportPort, 2}, {ieProtocolIdentifier, 1},
	}
	rec := put(nil, uint32(sysUptime-60_000), uint32(sysUptime-1000), lanHost, server,
		uint16(3), uint16(4), uint32(1500), uint32(2), uint16(5353), uint16(53), uint8(17))

	s := NewSession(exporterAddr, Limits{})
	records, res := decode(t, s, v9Packet(sysUptime, uint32(exportTime.Unix()), 42,
		v9TemplateSet(260, fields...), dataSet(260, rec)))
	if res.Version != NetFlowV9 || len(records) != 1 {
		t.Fatalf("result %+v, %d records", res, len(records))
	}
	r := records[0]
	if want := exportTime.Add(-time.Minute); !r.FlowStart.Equal(want) {
		t.Errorf("FlowStart = %v, want %v", r.FlowStart, want)
	}
	if want := exportTime.Add(-time.Second); !r.FlowEnd.Equal(want) {
		t.Errorf("FlowEnd = %v, want %v", r.FlowEnd, want)
	}
	if r.ObservationDomain != 42 || r.InIf != 3 || r.OutIf != 4 || r.Bytes != 1500 || r.Packets != 2 ||
		r.SrcPort != 5353 || r.DstPort != 53 || r.Protocol != 17 || r.SrcAddr != lanHost || r.DstAddr != server {
		t.Errorf("record = %+v", r)
	}
}

func TestSamplingFromOptions(t *testing.T) {
	t.Run("NetFlow v9 exporter-wide rate", func(t *testing.T) {
		s := NewSession(exporterAddr, Limits{})
		opts := v9OptionsTemplateSet(300, []field{{1, 4}}, []field{{ieSamplingInterval, 4}})
		decode(t, s, v9Packet(1000, uint32(exportTime.Unix()), 0,
			opts, dataSet(300, put(nil, uint32(0), uint32(100))),
			v9TemplateSet(301, field{ieOctetDeltaCount, 4}),
			dataSet(301, put(nil, uint32(1000)))))
		records, _ := decode(t, s, v9Packet(1000, uint32(exportTime.Unix()), 0,
			dataSet(301, put(nil, uint32(1000)))))
		if len(records) != 1 || records[0].SamplingRate != 100 || records[0].Bytes != 1000 {
			t.Errorf("records = %+v, want rate 100, unscaled bytes", records)
		}
	})

	t.Run("IPFIX per-selector rate and system init time", func(t *testing.T) {
		s := NewSession(exporterAddr, Limits{})
		boot := received.Add(-time.Hour)
		opts := ipfixOptionsTemplateSet(400,
			[]field{{ieSelectorID, 4}},
			[]field{{ieSamplingPacketInterval, 4}, {ieSamplingPacketSpace, 4}, {ieSystemInitTimeMilliseconds, 8}})
		// Selector 7 samples 1 packet in 10; selector 8 has no rate.
		optData := dataSet(400,
			put(nil, uint32(7), uint32(1), uint32(9), uint64(boot.UnixMilli())))
		tmpl := ipfixTemplateSet(401, field{ieSelectorID, 4}, field{ieFlowStartSysUpTime, 4})
		// The options data arrives before its template, so it waits.
		data := dataSet(401, put(nil, uint32(7), uint32(1000)), put(nil, uint32(8), uint32(1000)))
		_, res := decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 3, optData, tmpl, data))
		if res.TemplateMisses != 1 {
			t.Fatalf("result %+v", res)
		}
		decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 3, opts))
		records, _ := decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 3, optData, data))
		if len(records) != 2 {
			t.Fatalf("got %d records", len(records))
		}
		if records[0].SamplingRate != 10 || records[1].SamplingRate != 0 {
			t.Errorf("rates = %d, %d, want 10, 0", records[0].SamplingRate, records[1].SamplingRate)
		}
		if want := boot.Add(time.Second); !records[0].FlowStart.Equal(want) {
			t.Errorf("FlowStart = %v, want %v", records[0].FlowStart, want)
		}
	})
}

func TestNetFlowV5(t *testing.T) {
	const sysUptime = 100_000
	nsecs := uint32(250_000_000)
	export := exportTime.Add(250 * time.Millisecond)
	packet := v5Packet(sysUptime, uint32(exportTime.Unix()), nsecs, 0x4000|512,
		v5Record{src: lanHost, dst: server, nextHop: publicAddr, in: 1, out: 2, packets: 10, bytes: 5000,
			first: sysUptime - 20_000, last: sysUptime - 1000, srcPort: 1234, dstPort: 80, tcpFlags: 0x1b, proto: 6},
		v5Record{src: server, dst: lanHost, packets: 1, bytes: 60, first: sysUptime, last: sysUptime, proto: 1},
	)
	s := NewSession(exporterAddr, Limits{})
	records, res := decode(t, s, packet)
	if res.Version != NetFlowV5 || len(records) != 2 {
		t.Fatalf("result %+v, %d records", res, len(records))
	}
	want := flow.Record{
		TimeReceived: received,
		FlowStart:    export.Add(-20 * time.Second),
		FlowEnd:      export.Add(-time.Second),
		ExporterAddr: exporterAddr,
		InIf:         1,
		OutIf:        2,
		SrcAddr:      lanHost,
		DstAddr:      server,
		SrcPort:      1234,
		DstPort:      80,
		Protocol:     6,
		TCPFlags:     0x1b,
		Bytes:        5000,
		Packets:      10,
		SamplingRate: 512,
	}
	if records[0] != want {
		t.Errorf("record =\n%+v\nwant\n%+v", records[0], want)
	}
}

func TestMalformed(t *testing.T) {
	tmpl := ipfixTemplateSet(256, field{ieSourceTransportPort, 2})
	good := ipfixPacket(uint32(exportTime.Unix()), 0, tmpl, dataSet(256, put(nil, uint16(1))))
	withLength := func(p []byte, n uint16) []byte {
		p = append([]byte(nil), p...)
		p[2], p[3] = byte(n>>8), byte(n)
		return p
	}
	tests := []struct {
		name        string
		packet      []byte
		unsupported bool
	}{
		{"empty", nil, true},
		{"unknown version", []byte{0, 7, 0, 0}, true},
		{"sFlow v4", put(nil, uint32(4), uint32(1)), true},
		{"short sFlow v5", put(nil, uint32(5), uint32(1)), false},
		{"short IPFIX header", good[:10], false},
		{"IPFIX length beyond packet", withLength(good, uint16(len(good)+4)), false},
		{"IPFIX length below header", withLength(good, 8), false},
		{"set length too long", good[:len(good)-2], false},
		{"set length too short", ipfixPacket(0, 0, put(nil, uint16(256), uint16(2))), false},
		{"truncated template", ipfixPacket(0, 0, set(2, put(nil, uint16(256), uint16(3), uint16(7), uint16(2)))), false},
		{"short v9 header", v9Packet(0, 0, 0)[:12], false},
		{"short v5 header", v5Packet(0, 0, 0, 0)[:20], false},
		{"v5 count beyond packet", withLength(v5Packet(0, 0, 0, 0, v5Record{}), 3), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewSession(exporterAddr, Limits{})
			dst := []flow.Record{{Bytes: 1}}
			out, res, err := s.Decode(dst, tt.packet, received)
			if err == nil {
				t.Fatalf("no error; result %+v", res)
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

	// A malformed packet doesn't lose templates from earlier packets.
	s := NewSession(exporterAddr, Limits{})
	decode(t, s, good)
	if _, _, err := s.Decode(nil, good[:len(good)-2], received); err == nil {
		t.Fatal("no error for truncated packet")
	}
	if r, _ := decode(t, s, good); len(r) != 1 {
		t.Errorf("after a malformed packet: %d records, want 1", len(r))
	}
}

func TestRejectedTemplates(t *testing.T) {
	s := NewSession(exporterAddr, Limits{MaxTemplates: 1})
	decode(t, s, ipfixPacket(0, 0, ipfixTemplateSet(256, field{ieSourceTransportPort, 2})))
	// Refreshing an existing template is fine.
	_, res := decode(t, s, ipfixPacket(0, 0, ipfixTemplateSet(256, field{ieSourceTransportPort, 2})))
	if res.RejectedTemplates != 0 {
		t.Errorf("refresh rejected: %+v", res)
	}

	// A template over the limit, and one with an invalid ID, are ignored
	// without losing the rest of the packet.
	records, res := decode(t, s, ipfixPacket(0, 0,
		ipfixTemplateSet(257, field{ieSourceTransportPort, 2}),
		ipfixTemplateSet(100, field{ieSourceTransportPort, 2}),
		dataSet(256, put(nil, uint16(53))),
		dataSet(257, put(nil, uint16(80)))))
	if res.RejectedTemplates != 2 || res.TemplateMisses != 1 || len(records) != 1 || records[0].SrcPort != 53 {
		t.Errorf("result %+v, records %+v", res, records)
	}
	if s.Templates() != 1 {
		t.Errorf("Templates() = %d", s.Templates())
	}
}

func TestWithdrawAllByKind(t *testing.T) {
	setup := func() *Session {
		s := NewSession(exporterAddr, Limits{})
		decode(t, s, ipfixPacket(0, 0,
			ipfixTemplateSet(256, field{ieSourceTransportPort, 2}),
			ipfixTemplateSet(257, field{ieSourceTransportPort, 2}),
			ipfixOptionsTemplateSet(300, []field{{ieSelectorID, 4}}, []field{{ieSamplingInterval, 4}})))
		if s.Templates() != 3 {
			t.Fatalf("Templates() = %d", s.Templates())
		}
		return s
	}
	optionsOnly := func(s *Session) bool {
		_, ok := s.templates.templates[templateKey{10, 0, 300}]
		return s.Templates() == 1 && ok
	}

	// Template ID 2 in a template set withdraws only the data templates.
	s := setup()
	decode(t, s, ipfixPacket(0, 0, set(2, put(nil, uint16(2), uint16(0)))))
	if !optionsOnly(s) {
		t.Errorf("after withdrawing all data templates: %v", s.templates.templates)
	}

	// Template ID 3 in an options template set withdraws only the options
	// templates; the 4-byte withdrawal record must not break the packet.
	s = setup()
	records, _ := decode(t, s, ipfixPacket(0, 0,
		set(3, put(nil, uint16(3), uint16(0))),
		dataSet(256, put(nil, uint16(53)))))
	if s.Templates() != 2 || len(records) != 1 {
		t.Errorf("after withdrawing all options templates: %d templates, %d records", s.Templates(), len(records))
	}

	// A single options template withdrawal.
	s = setup()
	decode(t, s, ipfixPacket(0, 0, set(3, put(nil, uint16(300), uint16(0))), ipfixTemplateSet(258, field{ieSourceTransportPort, 2})))
	if _, ok := s.templates.templates[templateKey{10, 0, 300}]; ok || s.Templates() != 3 {
		t.Errorf("after withdrawing template 300: %v", s.templates.templates)
	}
}

// FuzzDecode checks that no input makes the decoder panic or append records
// from a packet it reports as malformed.
func FuzzDecode(f *testing.F) {
	f.Add(ipfixPacket(1, 0, ipfixTemplateSet(258, routerOSIPv4...), dataSet(258, routerOSIPv4Record(1, 2))))
	f.Add(ipfixPacket(1, 0, ipfixOptionsTemplateSet(400, []field{{ieSelectorID, 4}}, []field{{ieSamplingInterval, 4}})))
	f.Add(v9Packet(1, 2, 3, v9TemplateSet(256, field{ieSourceIPv4Address, 4}), dataSet(256, put(nil, lanHost))))
	f.Add(v9Packet(1, 2, 3, v9OptionsTemplateSet(300, []field{{1, 4}}, []field{{ieSamplingInterval, 4}})))
	f.Add(v5Packet(1, 2, 3, 4, v5Record{src: lanHost}))
	f.Add([]byte{0, 0, 0, 5})
	f.Add(sflowDatagram(1, counterSample(), flowSample(512, 3, 7,
		rawHeader(sflowHeaderEthernet, 1514, cat(ethernetHeader(etherTypeIPv4, 20), ipv4Header(6, 0, lanHost, server), tcpHeader(1, 2, 3))),
		extendedSwitch(20, 30))))
	f.Add(sflowDatagram(0, expandedFlowSample(1, 0, 1, 0, 2,
		rawHeader(sflowHeaderIPv6, 100, cat(ipv6Header(0, lanHost6, server6), put(nil, uint8(17), uint8(0), uint16(0), uint32(0)), udpHeader(1, 2))))))
	f.Fuzz(func(t *testing.T, packet []byte) {
		s := NewSession(exporterAddr, Limits{})
		// Decode twice so templates from the first pass are used.
		for range 2 {
			out, res, err := s.Decode(nil, packet, received)
			if res.Records != len(out) {
				t.Fatalf("Result.Records = %d, got %d records", res.Records, len(out))
			}
			if err != nil && !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) {
				t.Fatalf("unexpected error type: %v", err)
			}
		}
	})
}

func TestDataSetPadding(t *testing.T) {
	// Six-byte records padded to a multiple of four: the padding is ignored.
	s := NewSession(exporterAddr, Limits{})
	rec := put(nil, lanHost, uint16(80))
	records, _ := decode(t, s, ipfixPacket(uint32(exportTime.Unix()), 0,
		ipfixTemplateSet(256, field{ieSourceIPv4Address, 4}, field{ieSourceTransportPort, 2}),
		set(256, append(rec, rec...)[:12]), set(256, rec)))
	if len(records) != 3 {
		t.Fatalf("got %d records, want 3", len(records))
	}
	for _, r := range records {
		if r.SrcAddr != lanHost || r.SrcPort != 80 {
			t.Errorf("record = %+v", r)
		}
	}
}
