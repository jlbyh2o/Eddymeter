package decode

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// sFlow v5 datagrams (https://sflow.org/sflow_version_5.txt) are decoded
// here rather than with GoFlow2's sFlow package: GoFlow2 sizes some slices
// from untrusted counts in the datagram and rejects a whole datagram for an
// unknown sample format, which the sFlow specification says collectors must
// skip. Flowalyzer needs only flow samples and a few record types, which
// this decoder reads in place, without allocating.
//
// sFlow structures are XDR (RFC 4506): big-endian 32-bit words, with opaque
// data padded to a multiple of 4 bytes. Structure formats are 32-bit values
// with the enterprise number in the top 20 bits and the format in the low 12;
// only standard (enterprise 0) structures are read.

// Sample formats.
const (
	sflowFlowSample         = 1
	sflowExpandedFlowSample = 3
)

// Flow record formats.
const (
	sflowRawHeader      = 1
	sflowEthernet       = 2
	sflowIPv4           = 3
	sflowIPv6           = 4
	sflowExtendedSwitch = 1001
)

// Header protocols of the raw packet header record.
const (
	sflowHeaderEthernet = 1
	sflowHeaderIPv4     = 11
	sflowHeaderIPv6     = 12
)

// Interface formats, in the top 2 bits of a compact interface value or in
// the format word of an expanded one.
const (
	sflowIfSingle   = 0 // the value is an ifIndex
	sflowIfDiscard  = 1 // the packet was dropped; the value is the reason
	sflowIfMultiple = 2 // the packet went out several interfaces
)

// sflowIfInternal is the ifIndex sFlow uses for the agent itself: the packet
// came from or went to the device rather than through one of its ports.
const sflowIfInternal = 0x3fffffff

// xdr reads XDR-encoded values from a buffer. A read past the end sets
// short and returns zeros, so callers check once after a group of reads.
type xdr struct {
	b     []byte
	short bool
}

func (x *xdr) u32() uint32 {
	if len(x.b) < 4 {
		x.short, x.b = true, nil
		return 0
	}
	v := binary.BigEndian.Uint32(x.b)
	x.b = x.b[4:]
	return v
}

// opaque returns the next n bytes and skips the padding after them. Missing
// padding at the very end of the buffer is tolerated.
func (x *xdr) opaque(n uint32) []byte {
	if uint64(n) > uint64(len(x.b)) {
		x.short, x.b = true, nil
		return nil
	}
	v := x.b[:n:n]
	x.b = x.b[n:]
	pad := int(-n & 3)
	x.b = x.b[min(pad, len(x.b)):]
	return v
}

// skip skips n bytes, which must be a multiple of 4.
func (x *xdr) skip(n int) {
	if len(x.b) < n {
		x.short, x.b = true, nil
		return
	}
	x.b = x.b[n:]
}

// decodeSFlow decodes an sFlow datagram. Flow samples become one record
// each; counter samples and other samples are skipped. Structural errors,
// such as a sample longer than the datagram, make the whole datagram
// malformed. A sampled packet header that is cut short is not an error: the
// agent sends only the first bytes of each packet.
func (s *Session) decodeSFlow(dst []flow.Record, packet []byte, received time.Time) ([]flow.Record, error) {
	x := xdr{b: packet}
	if v := x.u32(); v != 5 {
		return dst, fmt.Errorf("%w: sFlow version %d isn't supported", ErrUnsupported, v)
	}
	switch addrType := x.u32(); addrType {
	case 0:
		// Unknown: the agent has no address, and none follows.
	case 1:
		x.skip(4)
	case 2:
		x.skip(16)
	default:
		if !x.short {
			return dst, fmt.Errorf("%w: sFlow agent address type %d is unknown", ErrMalformed, addrType)
		}
	}
	subAgent := x.u32()
	x.skip(8) // sequence number and uptime
	samples := x.u32()
	if x.short {
		return dst, fmt.Errorf("%w: sFlow datagram of %d bytes is shorter than its header", ErrMalformed, len(packet))
	}
	// Each sample takes at least 8 bytes, which bounds the loop.
	if uint64(samples)*8 > uint64(len(x.b)) {
		return dst, fmt.Errorf("%w: sFlow datagram of %d bytes is too short for %d samples", ErrMalformed, len(packet), samples)
	}

	base := flow.Record{
		TimeReceived:      received,
		FlowStart:         received,
		FlowEnd:           received,
		ExporterAddr:      s.exporter,
		ObservationDomain: subAgent,
	}
	for i := range samples {
		format, length := x.u32(), x.u32()
		body := x.opaque(length)
		if x.short {
			return dst, fmt.Errorf("%w: sFlow sample %d of %d doesn't fit the datagram", ErrMalformed, i+1, samples)
		}
		if format>>12 != 0 {
			continue // enterprise-specific
		}
		var err error
		switch format {
		case sflowFlowSample:
			dst, err = decodeFlowSample(dst, body, false, &base)
		case sflowExpandedFlowSample:
			dst, err = decodeFlowSample(dst, body, true, &base)
		}
		// Counter samples (2 and 4), drop notifications, and formats added
		// later are skipped.
		if err != nil {
			return dst, fmt.Errorf("%w: sFlow sample %d of %d: %w", ErrMalformed, i+1, samples, err)
		}
	}
	return dst, nil
}

// decodeFlowSample decodes a flow sample, compact or expanded, and appends
// its record if the sampled packet is IP.
func decodeFlowSample(dst []flow.Record, body []byte, expanded bool, base *flow.Record) ([]flow.Record, error) {
	x := xdr{b: body}
	var rate, inIf, outIf uint32
	if expanded {
		x.skip(12) // sequence number, source ID type and index
		rate = x.u32()
		x.skip(8) // sample pool, drops
		inFormat, inValue := x.u32(), x.u32()
		outFormat, outValue := x.u32(), x.u32()
		inIf, outIf = sflowIfIndex(inFormat, inValue), sflowIfIndex(outFormat, outValue)
	} else {
		x.skip(8) // sequence number, source ID
		rate = x.u32()
		x.skip(8) // sample pool, drops
		in, out := x.u32(), x.u32()
		inIf, outIf = sflowIfIndex(in>>30, in&0x3fffffff), sflowIfIndex(out>>30, out&0x3fffffff)
	}
	count := x.u32()
	if x.short {
		return dst, fmt.Errorf("flow sample of %d bytes is too short", len(body))
	}
	if uint64(count)*8 > uint64(len(x.b)) {
		return dst, fmt.Errorf("flow sample of %d bytes is too short for %d records", len(body), count)
	}

	var (
		hdr, ip       flow.Record // what the packet header and IP records describe
		hdrIP, ipSeen bool
		frameLen      uint32
		hasFrame      bool
		ipLen         uint32
		ethLen        uint32
		ethSeen       bool
		ethSrc        [6]byte
		ethDst        [6]byte
		swSrc, swDst  uint32
	)
	for i := range count {
		format, length := x.u32(), x.u32()
		data := x.opaque(length)
		if x.short {
			return dst, fmt.Errorf("flow record %d of %d doesn't fit the sample", i+1, count)
		}
		if format>>12 != 0 {
			continue // enterprise-specific
		}
		r := xdr{b: data}
		switch format {
		case sflowRawHeader:
			protocol, frame := r.u32(), r.u32()
			r.skip(4) // bytes stripped
			header := r.opaque(r.u32())
			if r.short {
				return dst, fmt.Errorf("raw packet header record %d of %d is too short", i+1, count)
			}
			frameLen, hasFrame = frame, true
			hdr = flow.Record{}
			hdrIP = parseSampledHeader(protocol, header, &hdr)
		case sflowEthernet:
			ethLen = r.u32()
			src, dstMAC := r.opaque(6), r.opaque(6)
			r.skip(4) // EtherType
			if r.short {
				return dst, fmt.Errorf("sampled Ethernet record %d of %d is too short", i+1, count)
			}
			ethSrc, ethDst, ethSeen = [6]byte(src), [6]byte(dstMAC), true
		case sflowIPv4, sflowIPv6:
			addrLen := uint32(4)
			if format == sflowIPv6 {
				addrLen = 16
			}
			ip = flow.Record{}
			ipLen = r.u32()
			ip.Protocol = uint8(r.u32()) //nolint:gosec // An IP protocol number.
			ip.SrcAddr = addrValue(r.opaque(addrLen))
			ip.DstAddr = addrValue(r.opaque(addrLen))
			ip.SrcPort = uint16(r.u32()) //nolint:gosec // A transport port.
			ip.DstPort = uint16(r.u32()) //nolint:gosec // A transport port.
			ip.TCPFlags = uint8(r.u32()) //nolint:gosec // The TCP flags byte.
			if r.short {
				return dst, fmt.Errorf("IP record %d of %d is too short", i+1, count)
			}
			ipSeen = true
		case sflowExtendedSwitch:
			swSrc = r.u32()
			r.skip(4) // priority
			swDst = r.u32()
			if r.short {
				return dst, fmt.Errorf("extended switch record %d of %d is too short", i+1, count)
			}
		}
	}

	var rec flow.Record
	switch {
	case hdrIP:
		rec = hdr
	case ipSeen:
		rec = ip
	default:
		// Not an IP packet (ARP or spanning tree, for example), or the
		// agent sent nothing that identifies it.
		return dst, nil
	}
	if rec.SrcMAC == ([6]byte{}) && rec.DstMAC == ([6]byte{}) && ethSeen {
		rec.SrcMAC, rec.DstMAC = ethSrc, ethDst
	}
	if swSrc&0xfff != 0 {
		rec.SrcVLAN = uint16(swSrc & 0xfff)
	}
	if swDst&0xfff != 0 {
		rec.DstVLAN = uint16(swDst & 0xfff)
	}
	switch {
	case hasFrame:
		rec.Bytes = uint64(frameLen)
	case ethSeen:
		rec.Bytes = uint64(ethLen)
	default:
		rec.Bytes = uint64(ipLen)
	}
	rec.Packets = 1
	rec.SamplingRate = rate
	rec.TimeReceived, rec.FlowStart, rec.FlowEnd = base.TimeReceived, base.FlowStart, base.FlowEnd
	rec.ExporterAddr, rec.ObservationDomain = base.ExporterAddr, base.ObservationDomain
	rec.InIf, rec.OutIf = inIf, outIf
	return append(dst, rec), nil
}

// sflowIfIndex maps an sFlow interface to the ifIndex stored with flows,
// where 0 means the device itself or no single known interface:
//
//   - a single interface keeps its ifIndex, except the agent's internal
//     interface (0x3FFFFFFF), which becomes 0, like a NetFlow record for
//     traffic to or from the router;
//   - an unknown interface (ifIndex 0) stays 0;
//   - a dropped packet, or one sent out several interfaces (flooding,
//     broadcast, or multicast), has no single output interface, so it gets
//     0.
func sflowIfIndex(format, value uint32) uint32 {
	if format != sflowIfSingle || value == sflowIfInternal {
		return 0
	}
	return value
}

// Header field offsets and values.
const (
	etherTypeIPv4  = 0x0800
	etherTypeIPv6  = 0x86dd
	etherTypeVLAN  = 0x8100
	etherTypeQinQ  = 0x88a8
	etherTypeQinQ2 = 0x9100 // pre-standard QinQ

	ipProtoHopByHop = 0
	ipProtoTCP      = 6
	ipProtoUDP      = 17
	ipProtoRouting  = 43
	ipProtoFragment = 44
	ipProtoAH       = 51
	ipProtoDstOpts  = 60
	ipProtoSCTP     = 132
	ipProtoUDPLite  = 136
)

// parseSampledHeader fills r from the first bytes of a sampled packet and
// reports whether it found an IP header. Whatever the header is too short
// to hold is left unset.
func parseSampledHeader(protocol uint32, h []byte, r *flow.Record) bool {
	switch protocol {
	case sflowHeaderEthernet:
		return parseEthernet(h, r)
	case sflowHeaderIPv4:
		return parseIPv4(h, r)
	case sflowHeaderIPv6:
		return parseIPv6(h, r)
	}
	return false
}

// parseEthernet reads an Ethernet header with up to two VLAN tags. The
// outer tag's VLAN ID becomes the source VLAN.
func parseEthernet(h []byte, r *flow.Record) bool {
	if len(h) < 14 {
		return false
	}
	r.DstMAC, r.SrcMAC = [6]byte(h[0:6]), [6]byte(h[6:12])
	etherType := be16(h[12:])
	h = h[14:]
	for tags := 0; tags < 2 && (etherType == etherTypeVLAN || etherType == etherTypeQinQ || etherType == etherTypeQinQ2); tags++ {
		if len(h) < 4 {
			return false
		}
		if tags == 0 {
			r.SrcVLAN = be16(h) & 0x0fff
		}
		etherType = be16(h[2:])
		h = h[4:]
	}
	switch etherType {
	case etherTypeIPv4:
		return parseIPv4(h, r)
	case etherTypeIPv6:
		return parseIPv6(h, r)
	}
	return false
}

// parseIPv4 reads an IPv4 header and, unless the packet is a non-first
// fragment, the ports and TCP flags after it.
func parseIPv4(h []byte, r *flow.Record) bool {
	if len(h) < 20 || h[0]>>4 != 4 {
		return false
	}
	headerLen := int(h[0]&0x0f) * 4
	if headerLen < 20 {
		return false
	}
	r.Protocol = h[9]
	r.SrcAddr = netip.AddrFrom4([4]byte(h[12:16]))
	r.DstAddr = netip.AddrFrom4([4]byte(h[16:20]))
	if fragmentOffset := be16(h[6:]) & 0x1fff; fragmentOffset == 0 && len(h) >= headerLen {
		parseTransport(h[headerLen:], r)
	}
	return true
}

// maxIPv6ExtensionHeaders bounds the extension headers parseIPv6 skips.
const maxIPv6ExtensionHeaders = 8

// parseIPv6 reads an IPv6 header, skips its extension headers, and reads
// the ports and TCP flags after them unless the packet is a non-first
// fragment.
func parseIPv6(h []byte, r *flow.Record) bool {
	if len(h) < 40 || h[0]>>4 != 6 {
		return false
	}
	r.SrcAddr = netip.AddrFrom16([16]byte(h[8:24]))
	r.DstAddr = netip.AddrFrom16([16]byte(h[24:40]))
	next := h[6]
	h = h[40:]
	for range maxIPv6ExtensionHeaders {
		var size int
		switch next {
		case ipProtoHopByHop, ipProtoRouting, ipProtoDstOpts:
			if len(h) >= 2 {
				size = (int(h[1]) + 1) * 8
			}
		case ipProtoAH:
			if len(h) >= 2 {
				size = (int(h[1]) + 2) * 4
			}
		case ipProtoFragment:
			if len(h) >= 8 && be16(h[2:])>>3 != 0 {
				// A later fragment: the transport header isn't in it.
				r.Protocol = h[0]
				return true
			}
			size = 8
		default:
			r.Protocol = next
			parseTransport(h, r)
			return true
		}
		if size == 0 || len(h) < size {
			break // Cut short; the transport protocol is unknown.
		}
		next = h[0]
		h = h[size:]
	}
	r.Protocol = next
	return true
}

// parseTransport reads the ports, and for TCP the flags, from the start of
// a transport header of protocol r.Protocol.
func parseTransport(h []byte, r *flow.Record) {
	switch r.Protocol {
	case ipProtoTCP, ipProtoUDP, ipProtoSCTP, ipProtoUDPLite:
	default:
		return
	}
	if len(h) < 4 {
		return
	}
	r.SrcPort, r.DstPort = be16(h), be16(h[2:])
	if r.Protocol == ipProtoTCP && len(h) >= 14 {
		r.TCPFlags = h[13]
	}
}
