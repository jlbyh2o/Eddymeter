package decode

import (
	"encoding/binary"
	"fmt"
	"net/netip"
)

// This file builds NetFlow v5, NetFlow v9, and IPFIX packets for tests.

// field is a template field: an information element and its length.
type field struct {
	typ, length uint16
}

// put appends values in network byte order. It accepts uint8, uint16,
// uint32, uint64, []byte, and netip.Addr.
func put(b []byte, values ...any) []byte {
	for _, v := range values {
		switch v := v.(type) {
		case uint8:
			b = append(b, v)
		case uint16:
			b = binary.BigEndian.AppendUint16(b, v)
		case uint32:
			b = binary.BigEndian.AppendUint32(b, v)
		case uint64:
			b = binary.BigEndian.AppendUint64(b, v)
		case []byte:
			b = append(b, v...)
		case netip.Addr:
			if !v.IsValid() {
				v = netip.IPv4Unspecified()
			}
			b = append(b, v.AsSlice()...)
		default:
			panic(fmt.Sprintf("put: unsupported type %T", v))
		}
	}
	return b
}

// set wraps a body in a set header, padding it to a multiple of 4 bytes.
func set(id uint16, body []byte) []byte {
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	return append(put(nil, id, uint16(4+len(body))), body...)
}

// templateRecord encodes a template record.
func templateRecord(id uint16, fields ...field) []byte {
	b := put(nil, id, uint16(len(fields)))
	for _, f := range fields {
		b = put(b, f.typ, f.length)
	}
	return b
}

// ipfixTemplateSet is an IPFIX template set with one template.
func ipfixTemplateSet(id uint16, fields ...field) []byte {
	return set(2, templateRecord(id, fields...))
}

// v9TemplateSet is a NetFlow v9 template flowset with one template.
func v9TemplateSet(id uint16, fields ...field) []byte {
	return set(0, templateRecord(id, fields...))
}

// ipfixOptionsTemplateSet is an IPFIX options template set.
func ipfixOptionsTemplateSet(id uint16, scopes, options []field) []byte {
	b := put(nil, id, uint16(len(scopes)+len(options)), uint16(len(scopes)))
	for _, f := range append(scopes, options...) {
		b = put(b, f.typ, f.length)
	}
	return set(3, b)
}

// v9OptionsTemplateSet is a NetFlow v9 options template flowset.
func v9OptionsTemplateSet(id uint16, scopes, options []field) []byte {
	b := put(nil, id, uint16(4*len(scopes)), uint16(4*len(options)))
	for _, f := range append(scopes, options...) {
		b = put(b, f.typ, f.length)
	}
	return set(1, b)
}

// dataSet is a data set of records encoded with put. It isn't padded:
// padding must be shorter than a record (RFC 7011, section 3.3.1), and test
// records can be a single byte.
func dataSet(templateID uint16, records ...[]byte) []byte {
	var body []byte
	for _, r := range records {
		body = append(body, r...)
	}
	return append(put(nil, templateID, uint16(4+len(body))), body...)
}

// ipfixPacket is an IPFIX message.
func ipfixPacket(exportTime, domain uint32, sets ...[]byte) []byte {
	var body []byte
	for _, s := range sets {
		body = append(body, s...)
	}
	return append(put(nil, uint16(10), uint16(16+len(body)), exportTime, uint32(1), domain), body...)
}

// v9Packet is a NetFlow v9 packet.
func v9Packet(sysUptime, unixSecs, sourceID uint32, sets ...[]byte) []byte {
	b := put(nil, uint16(9), uint16(len(sets)), sysUptime, unixSecs, uint32(1), sourceID)
	for _, s := range sets {
		b = append(b, s...)
	}
	return b
}

// v5Record is one NetFlow v5 record.
type v5Record struct {
	src, dst, nextHop netip.Addr
	in, out           uint16
	packets, bytes    uint32
	first, last       uint32
	srcPort, dstPort  uint16
	tcpFlags, proto   uint8
}

// v5Packet is a NetFlow v5 packet.
func v5Packet(sysUptime, unixSecs, unixNsecs uint32, sampling uint16, records ...v5Record) []byte {
	b := put(nil, uint16(5), uint16(len(records)), sysUptime, unixSecs, unixNsecs,
		uint32(1), uint8(0), uint8(0), sampling)
	for _, r := range records {
		b = put(b, r.src, r.dst, r.nextHop, r.in, r.out, r.packets, r.bytes, r.first, r.last,
			r.srcPort, r.dstPort, uint8(0), r.tcpFlags, r.proto, uint8(0),
			uint16(0), uint16(0), uint8(0), uint8(0), uint16(0))
	}
	return b
}
