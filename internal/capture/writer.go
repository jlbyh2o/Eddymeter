package capture

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
)

// maxPayload is the largest UDP payload that fits in an IPv4 datagram.
const maxPayload = 65535 - ipv4HeaderLen - udpHeaderLen

// Writer writes UDP datagrams to a pcap file with nanosecond timestamps and
// the raw IP link type, building IP and UDP headers for each datagram.
type Writer struct {
	w   io.Writer
	buf []byte
}

// NewWriter writes the pcap file header to w and returns a Writer.
func NewWriter(w io.Writer) (*Writer, error) {
	var hdr [fileHeaderLen]byte
	binary.LittleEndian.PutUint32(hdr[0:], magicNanoseconds)
	binary.LittleEndian.PutUint16(hdr[4:], 2) // version 2.4
	binary.LittleEndian.PutUint16(hdr[6:], 4)
	binary.LittleEndian.PutUint32(hdr[16:], maxSnapLen)
	binary.LittleEndian.PutUint32(hdr[20:], linkTypeRaw)
	if _, err := w.Write(hdr[:]); err != nil {
		return nil, err
	}
	return &Writer{w: w}, nil
}

// Write appends one datagram. Src and Dst must both be valid; if their
// address families differ, Dst is replaced by the unspecified address of
// Src's family (this happens when a dual-stack socket receives IPv4).
func (w *Writer) Write(p Packet) error {
	if len(p.Payload) > maxPayload {
		return fmt.Errorf("payload of %d bytes is too large for a UDP datagram", len(p.Payload))
	}
	if !p.Src.IsValid() || !p.Dst.IsValid() {
		return errors.New("packet needs valid source and destination addresses")
	}
	src, dst := p.Src.Addr().Unmap(), p.Dst.Addr().Unmap()
	if src.Is4() != dst.Is4() {
		if src.Is4() {
			dst = netip.IPv4Unspecified()
		} else {
			dst = netip.IPv6Unspecified()
		}
	}

	ipLen := ipv4HeaderLen
	if !src.Is4() {
		ipLen = ipv6HeaderLen
	}
	udpLen := udpHeaderLen + len(p.Payload)
	frameLen := ipLen + udpLen

	need := recordHeaderLen + frameLen
	if cap(w.buf) < need {
		w.buf = make([]byte, need)
	}
	b := w.buf[:need]
	clear(b)

	ts := p.Time
	binary.LittleEndian.PutUint32(b[0:], uint32(ts.Unix()))       //nolint:gosec // pcap stores 32-bit seconds.
	binary.LittleEndian.PutUint32(b[4:], uint32(ts.Nanosecond())) //nolint:gosec // Always below 1e9.
	binary.LittleEndian.PutUint32(b[8:], uint32(frameLen))        //nolint:gosec // Bounded by maxPayload.
	binary.LittleEndian.PutUint32(b[12:], uint32(frameLen))       //nolint:gosec // Bounded by maxPayload.

	frame := b[recordHeaderLen:]
	udp := frame[ipLen:]
	if src.Is4() {
		putIPv4Header(frame, src, dst, frameLen)
	} else {
		putIPv6Header(frame, src, dst, udpLen)
	}
	binary.BigEndian.PutUint16(udp[0:], p.Src.Port())
	binary.BigEndian.PutUint16(udp[2:], p.Dst.Port())
	binary.BigEndian.PutUint16(udp[4:], uint16(udpLen)) //nolint:gosec // Bounded by maxPayload.
	copy(udp[udpHeaderLen:], p.Payload)
	binary.BigEndian.PutUint16(udp[6:], udpChecksum(src, dst, udp))

	_, err := w.w.Write(b)
	return err
}

func putIPv4Header(b []byte, src, dst netip.Addr, totalLen int) {
	b[0] = 0x45                                         // version 4, 5-word header
	binary.BigEndian.PutUint16(b[2:], uint16(totalLen)) //nolint:gosec // Bounded by maxPayload.
	b[8] = defaultHopLimit
	b[9] = protoUDP
	s, d := src.As4(), dst.As4()
	copy(b[12:16], s[:])
	copy(b[16:20], d[:])
	binary.BigEndian.PutUint16(b[10:], ^fold(onesSum(0, b[:ipv4HeaderLen])))
}

func putIPv6Header(b []byte, src, dst netip.Addr, payloadLen int) {
	b[0] = 0x60                                           // version 6
	binary.BigEndian.PutUint16(b[4:], uint16(payloadLen)) //nolint:gosec // Bounded by maxPayload.
	b[6] = protoUDP
	b[7] = defaultHopLimit
	s, d := src.As16(), dst.As16()
	copy(b[8:24], s[:])
	copy(b[24:40], d[:])
}

// udpChecksum computes the UDP checksum over the pseudo-header and the
// datagram, whose checksum field must be zero.
func udpChecksum(src, dst netip.Addr, udp []byte) uint16 {
	var sum uint32
	sum = onesSum(sum, src.AsSlice())
	sum = onesSum(sum, dst.AsSlice())
	sum += protoUDP + uint32(len(udp)) //nolint:gosec // Bounded by maxPayload.
	sum = onesSum(sum, udp)
	c := ^fold(sum)
	if c == 0 {
		// Zero means "no checksum", so a computed zero is sent as all ones.
		c = 0xffff
	}
	return c
}

// onesSum adds b to sum as big-endian 16-bit words, for the Internet checksum.
func onesSum(sum uint32, b []byte) uint32 {
	for len(b) >= 2 {
		sum += uint32(binary.BigEndian.Uint16(b))
		b = b[2:]
	}
	if len(b) == 1 {
		sum += uint32(b[0]) << 8
	}
	return uint32(fold(sum))
}

func fold(sum uint32) uint16 {
	for sum > 0xffff {
		sum = sum&0xffff + sum>>16
	}
	return uint16(sum)
}
