// Package capture reads and writes UDP datagrams in the classic pcap file
// format, so flow exports can be recorded once and replayed many times.
//
// The reader accepts captures from tcpdump and similar tools (Ethernet,
// Linux cooked, raw IP, and BSD loopback link types) and returns only
// unfragmented UDP datagrams. The writer produces raw-IP captures that
// Wireshark and tcpdump can open. The pcapng format is not supported; convert
// such files with `editcap -F pcap in.pcapng out.pcap`.
package capture

import (
	"net/netip"
	"time"
)

// Packet is one UDP datagram from a capture.
type Packet struct {
	// Time is when the datagram was captured.
	Time time.Time
	// Src is the sender: for flow exports, the exporter.
	Src netip.AddrPort
	// Dst is the address the datagram was sent to.
	Dst netip.AddrPort
	// Payload is the UDP payload: one flow export packet.
	Payload []byte
}

// Link-layer header types, from https://www.tcpdump.org/linktypes.html.
const (
	linkTypeNull     = 0
	linkTypeEthernet = 1
	linkTypeRaw      = 101
	linkTypeLinuxSLL = 113
	linkTypeIPv4     = 228
	linkTypeIPv6     = 229
	linkTypeLoop     = 108
	linkTypeSLL2     = 276
)

// File header magic numbers, as read in the file's own byte order.
const (
	magicMicroseconds = 0xa1b2c3d4
	magicNanoseconds  = 0xa1b23c4d
)

const (
	fileHeaderLen   = 24
	recordHeaderLen = 16
	// maxSnapLen bounds a single record, so a corrupt length can't make the
	// reader allocate without limit.
	maxSnapLen = 1 << 18
)

const (
	protoUDP        = 17
	etherTypeIPv4   = 0x0800
	etherTypeIPv6   = 0x86dd
	etherTypeVLAN   = 0x8100
	etherTypeQinQ   = 0x88a8
	ipv4HeaderLen   = 20
	ipv6HeaderLen   = 40
	udpHeaderLen    = 8
	defaultHopLimit = 64
)
