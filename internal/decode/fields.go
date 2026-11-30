package decode

import (
	"encoding/binary"
	"math"
	"net/netip"
	"time"

	"github.com/netsampler/goflow2/v2/decoders/netflow"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// Information elements used by the decoder, from the IANA IPFIX registry
// (https://www.iana.org/assignments/ipfix/). NetFlow v9 field types 1-127
// share these numbers.
const (
	ieOctetDeltaCount             = 1
	iePacketDeltaCount            = 2
	ieProtocolIdentifier          = 4
	ieTCPControlBits              = 6
	ieSourceTransportPort         = 7
	ieSourceIPv4Address           = 8
	ieIngressInterface            = 10
	ieDestinationTransportPort    = 11
	ieDestinationIPv4Address      = 12
	ieEgressInterface             = 14
	ieFlowEndSysUpTime            = 21
	ieFlowStartSysUpTime          = 22
	ieSourceIPv6Address           = 27
	ieDestinationIPv6Address      = 28
	ieSamplingInterval            = 34
	ieSamplerID                   = 48
	ieSamplerRandomInterval       = 50
	ieSourceMacAddress            = 56
	iePostDestinationMacAddress   = 57
	ieVlanID                      = 58
	iePostVlanID                  = 59
	ieDestinationMacAddress       = 80
	iePostSourceMacAddress        = 81
	ieOctetTotalCount             = 85
	iePacketTotalCount            = 86
	ieFlowStartSeconds            = 150
	ieFlowEndSeconds              = 151
	ieFlowStartMilliseconds       = 152
	ieFlowEndMilliseconds         = 153
	ieFlowStartMicroseconds       = 154
	ieFlowEndMicroseconds         = 155
	ieFlowStartNanoseconds        = 156
	ieFlowEndNanoseconds          = 157
	ieFlowStartDeltaMicroseconds  = 158
	ieFlowEndDeltaMicroseconds    = 159
	ieSystemInitTimeMilliseconds  = 160
	ieFlowDurationMilliseconds    = 161
	ieFlowDurationMicroseconds    = 162
	iePostNATSourceIPv4Address    = 225
	iePostNATDestinationIPv4Addr  = 226
	iePostNAPTSourceTransportPort = 227
	iePostNAPTDestTransportPort   = 228
	ieDot1qVlanID                 = 243
	iePostDot1qVlanID             = 254
	iePostNATSourceIPv6Address    = 281
	iePostNATDestinationIPv6Addr  = 282
	ieSelectorID                  = 302
	ieSamplingPacketInterval      = 305
	ieSamplingPacketSpace         = 306
)

// ntpEpochOffset is the number of seconds from 1900-01-01 (the NTP epoch,
// used by the IPFIX dateTimeMicroseconds and dateTimeNanoseconds types) to
// the Unix epoch.
const ntpEpochOffset = 2208988800

// packetContext carries the export packet's header values that records need
// to compute absolute times.
type packetContext struct {
	exporter netip.Addr
	version  Version
	domain   uint32
	received time.Time
	// exportTime is the export time from the packet header, or zero.
	exportTime time.Time
	// sysUptime is the exporter's uptime in milliseconds at export time,
	// from the NetFlow v5 and v9 headers.
	sysUptime    uint32
	hasSysUptime bool
}

// flowTimes collects the time-related values of one record.
type flowTimes struct {
	start, end         time.Time // absolute times
	startUp, endUp     uint32    // uptime-relative, in milliseconds
	hasStartUp         bool
	hasEndUp           bool
	startDelta         uint32 // microseconds before the export time
	endDelta           uint32
	hasStartDelta      bool
	hasEndDelta        bool
	systemInit         time.Time
	duration           time.Duration
	hasDuration        bool
	packetSpace        uint64 // samplingPacketSpace
	packetInterval     uint64 // samplingPacketInterval
	hasPacketSelection bool
}

// mapRecord converts one decoded NetFlow v9 or IPFIX data record into a flow
// record. Enterprise-specific fields are ignored.
func (s *Session) mapRecord(pc *packetContext, values []netflow.DataField) flow.Record {
	r := flow.Record{
		TimeReceived:      pc.received,
		ExporterAddr:      pc.exporter,
		ObservationDomain: pc.domain,
	}
	var (
		ft                       flowTimes
		totalBytes, totalPackets uint64
		hasDeltaBytes, hasDeltaP bool
		samplerID                uint32
		hasSamplerID             bool
		srcMACSet, dstMACSet     bool
	)

	for i := range values {
		f := &values[i]
		if f.PenProvided {
			continue
		}
		b, ok := f.Value.([]byte)
		if !ok {
			continue
		}
		switch f.Type {
		case ieOctetDeltaCount:
			r.Bytes, hasDeltaBytes = beUint[uint64](b)
		case iePacketDeltaCount:
			r.Packets, hasDeltaP = beUint[uint64](b)
		case ieOctetTotalCount:
			totalBytes, _ = beUint[uint64](b)
		case iePacketTotalCount:
			totalPackets, _ = beUint[uint64](b)
		case ieProtocolIdentifier:
			r.Protocol = low[uint8](b)
		case ieTCPControlBits:
			// IPFIX defines 16 bits; the low 8 are the classic TCP flags.
			r.TCPFlags = low[uint8](b)
		case ieSourceTransportPort:
			r.SrcPort = low[uint16](b)
		case ieDestinationTransportPort:
			r.DstPort = low[uint16](b)
		case ieSourceIPv4Address, ieSourceIPv6Address:
			r.SrcAddr = addrValue(b)
		case ieDestinationIPv4Address, ieDestinationIPv6Address:
			r.DstAddr = addrValue(b)
		case ieIngressInterface:
			r.InIf = low[uint32](b)
		case ieEgressInterface:
			r.OutIf = low[uint32](b)
		case iePostNATSourceIPv4Address, iePostNATSourceIPv6Address:
			r.NATSrcAddr = natAddrValue(b)
		case iePostNATDestinationIPv4Addr, iePostNATDestinationIPv6Addr:
			r.NATDstAddr = natAddrValue(b)
		case iePostNAPTSourceTransportPort:
			r.NATSrcPort = low[uint16](b)
		case iePostNAPTDestTransportPort:
			r.NATDstPort = low[uint16](b)
		case ieVlanID, ieDot1qVlanID:
			if r.SrcVLAN == 0 {
				r.SrcVLAN = low[uint16](b) & 0x0fff
			}
		case iePostVlanID, iePostDot1qVlanID:
			if r.DstVLAN == 0 {
				r.DstVLAN = low[uint16](b) & 0x0fff
			}
		// In NetFlow v9, 56/80 are the incoming source and destination MACs
		// and 81/57 the outgoing ones; IPFIX uses the same numbers. Prefer the
		// incoming (pre-forwarding) values.
		case ieSourceMacAddress:
			srcMACSet = macValue(&r.SrcMAC, b) || srcMACSet
		case ieDestinationMacAddress:
			dstMACSet = macValue(&r.DstMAC, b) || dstMACSet
		case iePostSourceMacAddress:
			if !srcMACSet {
				macValue(&r.SrcMAC, b)
			}
		case iePostDestinationMacAddress:
			if !dstMACSet {
				macValue(&r.DstMAC, b)
			}
		case ieSamplingInterval, ieSamplerRandomInterval:
			if v, ok := beUint[uint64](b); ok && v > 0 {
				r.SamplingRate = clampUint32(v)
			}
		case ieSamplingPacketInterval:
			ft.packetInterval, _ = beUint[uint64](b)
			ft.hasPacketSelection = true
		case ieSamplingPacketSpace:
			ft.packetSpace, _ = beUint[uint64](b)
			ft.hasPacketSelection = true
		case ieSamplerID, ieSelectorID:
			samplerID, hasSamplerID = beUint[uint32](b)
		default:
			collectTime(&ft, f.Type, b)
		}
	}

	if !hasDeltaBytes {
		r.Bytes = totalBytes
	}
	if !hasDeltaP {
		r.Packets = totalPackets
	}
	if r.SamplingRate == 0 && ft.hasPacketSelection && ft.packetInterval > 0 {
		r.SamplingRate = clampUint32((ft.packetInterval + ft.packetSpace) / ft.packetInterval)
	}
	if r.SamplingRate == 0 {
		r.SamplingRate = s.samplingRate(pc.domain, samplerID, hasSamplerID)
	}
	if ft.systemInit.IsZero() {
		ft.systemInit = s.systemInit[pc.domain]
	}
	r.FlowStart, r.FlowEnd = pc.flowTimes(&ft)
	return r
}

// collectTime records a time-related field in ft.
func collectTime(ft *flowTimes, typ uint16, b []byte) {
	v, ok := beUint[uint64](b)
	if !ok {
		return
	}
	switch typ {
	case ieFlowStartSeconds:
		ft.start = time.Unix(toInt64(v), 0)
	case ieFlowEndSeconds:
		ft.end = time.Unix(toInt64(v), 0)
	case ieFlowStartMilliseconds:
		ft.start = time.UnixMilli(toInt64(v))
	case ieFlowEndMilliseconds:
		ft.end = time.UnixMilli(toInt64(v))
	case ieFlowStartMicroseconds, ieFlowStartNanoseconds:
		ft.start = ntpTime(v)
	case ieFlowEndMicroseconds, ieFlowEndNanoseconds:
		ft.end = ntpTime(v)
	case ieFlowStartSysUpTime:
		ft.startUp, ft.hasStartUp = low[uint32](b), true
	case ieFlowEndSysUpTime:
		ft.endUp, ft.hasEndUp = low[uint32](b), true
	case ieFlowStartDeltaMicroseconds:
		ft.startDelta, ft.hasStartDelta = low[uint32](b), true
	case ieFlowEndDeltaMicroseconds:
		ft.endDelta, ft.hasEndDelta = low[uint32](b), true
	case ieSystemInitTimeMilliseconds:
		if v > 0 {
			ft.systemInit = time.UnixMilli(toInt64(v))
		}
	case ieFlowDurationMilliseconds:
		ft.duration, ft.hasDuration = time.Duration(toInt64(v))*time.Millisecond, true
	case ieFlowDurationMicroseconds:
		ft.duration, ft.hasDuration = time.Duration(toInt64(v))*time.Microsecond, true
	}
}

// flowTimes returns a record's absolute start and end times, in UTC.
//
// In order of preference, it uses absolute time fields; uptime-relative
// fields with the packet header's uptime (NetFlow v5 and v9) or the
// exporter's system init time (IPFIX); deltas from the export time; and
// finally the export time itself, or the receive time if the packet has no
// export time.
func (pc *packetContext) flowTimes(ft *flowTimes) (start, end time.Time) {
	start, end = ft.start, ft.end
	if start.IsZero() && ft.hasStartUp {
		start = pc.uptimeToTime(ft.startUp, ft.systemInit)
	}
	if end.IsZero() && ft.hasEndUp {
		end = pc.uptimeToTime(ft.endUp, ft.systemInit)
	}
	if !pc.exportTime.IsZero() {
		if start.IsZero() && ft.hasStartDelta {
			start = pc.exportTime.Add(-time.Duration(ft.startDelta) * time.Microsecond)
		}
		if end.IsZero() && ft.hasEndDelta {
			end = pc.exportTime.Add(-time.Duration(ft.endDelta) * time.Microsecond)
		}
	}
	if ft.hasDuration {
		switch {
		case start.IsZero() && !end.IsZero():
			start = end.Add(-ft.duration)
		case end.IsZero() && !start.IsZero():
			end = start.Add(ft.duration)
		}
	}
	switch {
	case start.IsZero() && end.IsZero():
		fallback := pc.exportTime
		if fallback.IsZero() {
			fallback = pc.received
		}
		start, end = fallback, fallback
	case start.IsZero():
		start = end
	case end.IsZero():
		end = start
	}
	return start.UTC(), end.UTC()
}

// uptimeToTime converts an uptime-relative value in milliseconds to an
// absolute time, or returns the zero time if the packet doesn't say when the
// exporter started.
func (pc *packetContext) uptimeToTime(up uint32, systemInit time.Time) time.Time {
	if pc.hasSysUptime && !pc.exportTime.IsZero() {
		// The signed difference handles the 32-bit uptime wrapping around
		// (every 49.7 days) between the flow and the export.
		before := int32(pc.sysUptime - up) //nolint:gosec // The wraparound is intended.
		return pc.exportTime.Add(-time.Duration(before) * time.Millisecond)
	}
	if systemInit.IsZero() {
		return time.Time{}
	}
	ms := int64(up)
	if !pc.exportTime.IsZero() {
		// The uptime is 32 bits of milliseconds, so it wraps every 49.7 days.
		// Add the number of wraps that puts the flow closest to the export
		// time.
		uptimeAtExport := pc.exportTime.Sub(systemInit).Milliseconds()
		if wraps := (uptimeAtExport - ms + 1<<31) >> 32; wraps > 0 {
			ms += wraps << 32
		}
	}
	return systemInit.Add(time.Duration(ms) * time.Millisecond)
}

// applyOptions records the exporter-wide values in an options data record:
// the system init time and sampling rates. In NetFlow v9, scope field types
// are a separate numbering, so only option fields are read.
func (s *Session) applyOptions(version Version, domain uint32, rec netflow.OptionsDataRecord) {
	var (
		samplerID          uint32
		rate               uint64
		interval, space    uint64
		hasPacketSelection bool
		systemInit         time.Time
	)
	visit := func(values []netflow.DataField) {
		for i := range values {
			f := &values[i]
			b, ok := f.Value.([]byte)
			if f.PenProvided || !ok {
				continue
			}
			v, ok := beUint[uint64](b)
			if !ok {
				continue
			}
			switch f.Type {
			case ieSamplerID, ieSelectorID:
				samplerID = low[uint32](b)
			case ieSamplingInterval, ieSamplerRandomInterval:
				rate = v
			case ieSamplingPacketInterval:
				interval, hasPacketSelection = v, true
			case ieSamplingPacketSpace:
				space, hasPacketSelection = v, true
			case ieSystemInitTimeMilliseconds:
				if v > 0 {
					systemInit = time.UnixMilli(toInt64(v))
				}
			}
		}
	}
	if version == IPFIX {
		visit(rec.ScopesValues)
	}
	visit(rec.OptionsValues)

	if rate == 0 && hasPacketSelection && interval > 0 {
		rate = (interval + space) / interval
	}
	if rate > 0 {
		key := samplerKey{domain, samplerID}
		if _, ok := s.sampling[key]; ok || len(s.sampling) < s.limits.MaxTemplates {
			s.sampling[key] = clampUint32(rate)
		}
	}
	if !systemInit.IsZero() {
		if _, ok := s.systemInit[domain]; ok || len(s.systemInit) < s.limits.MaxTemplates {
			s.systemInit[domain] = systemInit
		}
	}
}

// samplerKey identifies a sampler announced in options data. ID 0 is the
// observation domain's default.
type samplerKey struct {
	domain uint32
	id     uint32
}

// samplingRate returns the rate announced in options data for a sampler, or
// the observation domain's default rate, or 0 if none is known.
func (s *Session) samplingRate(domain, samplerID uint32, hasSamplerID bool) uint32 {
	if hasSamplerID {
		if rate, ok := s.sampling[samplerKey{domain, samplerID}]; ok {
			return rate
		}
	}
	return s.sampling[samplerKey{domain, 0}]
}

// unsigned is the set of unsigned integer types fields are decoded into.
type unsigned interface {
	~uint8 | ~uint16 | ~uint32 | ~uint64
}

// beUint decodes a big-endian unsigned integer of 1 to 8 bytes into T,
// keeping the low bits if the value is wider than T. IPFIX allows exporters
// to send integers in fewer bytes than their type (reduced-size encoding,
// RFC 7011 section 6.2).
func beUint[T unsigned](b []byte) (T, bool) {
	if len(b) == 0 || len(b) > 8 {
		return 0, false
	}
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return T(v), true
}

// low decodes an unsigned integer like beUint, or returns 0 if it has more
// than 8 bytes.
func low[T unsigned](b []byte) T {
	v, _ := beUint[T](b)
	return v
}

// toInt64 converts v, saturating at the largest int64.
func toInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func clampUint32(v uint64) uint32 {
	if v > 0xffffffff {
		return 0xffffffff
	}
	return uint32(v)
}

// addrValue decodes a 4-byte IPv4 or 16-byte IPv6 address.
func addrValue(b []byte) netip.Addr {
	switch len(b) {
	case 4:
		return netip.AddrFrom4([4]byte(b))
	case 16:
		return netip.AddrFrom16([16]byte(b))
	}
	return netip.Addr{}
}

// natAddrValue decodes a post-NAT address. An all-zero address means the
// exporter has no translated address for the record, so it's treated as
// absent.
func natAddrValue(b []byte) netip.Addr {
	a := addrValue(b)
	if a.IsUnspecified() {
		return netip.Addr{}
	}
	return a
}

// macValue copies a 6-byte MAC address into dst and reports whether it did.
func macValue(dst *[6]byte, b []byte) bool {
	if len(b) != 6 {
		return false
	}
	copy(dst[:], b)
	return true
}

// ntpTime converts a 64-bit NTP timestamp (seconds since 1900 in the high 32
// bits, a binary fraction of a second in the low 32 bits).
func ntpTime(v uint64) time.Time {
	secs := int64(v>>32) - ntpEpochOffset
	nanos := (v & 0xffffffff) * uint64(time.Second) >> 32
	return time.Unix(secs, toInt64(nanos))
}

// be16 reads a big-endian 16-bit integer.
func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
