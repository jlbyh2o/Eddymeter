package capture

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"time"
)

// SkipCounts counts captured frames the reader passed over.
type SkipCounts struct {
	// NotUDP counts frames that aren't IPv4 or IPv6 UDP datagrams.
	NotUDP int
	// Fragments counts IP fragments, which the reader doesn't reassemble.
	Fragments int
	// Truncated counts frames cut short by the capture's snapshot length.
	Truncated int
	// Malformed counts frames with inconsistent headers.
	Malformed int
}

// Total returns the number of skipped frames.
func (s SkipCounts) Total() int {
	return s.NotUDP + s.Fragments + s.Truncated + s.Malformed
}

// Reader reads UDP datagrams from a classic pcap file.
type Reader struct {
	r        io.Reader
	order    binary.ByteOrder
	nanos    bool
	linkType uint32
	header   [recordHeaderLen]byte
	skipped  SkipCounts
}

// ErrPcapNG is returned for files in the pcapng format.
var ErrPcapNG = errors.New("pcapng files aren't supported; convert with `editcap -F pcap in.pcapng out.pcap`")

// NewReader reads the file header from r and returns a Reader.
func NewReader(r io.Reader) (*Reader, error) {
	var hdr [fileHeaderLen]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, errors.New("not a pcap file: too short")
		}
		return nil, err
	}

	rd := &Reader{r: r}
	switch {
	case binary.LittleEndian.Uint32(hdr[0:]) == magicMicroseconds:
		rd.order = binary.LittleEndian
	case binary.BigEndian.Uint32(hdr[0:]) == magicMicroseconds:
		rd.order = binary.BigEndian
	case binary.LittleEndian.Uint32(hdr[0:]) == magicNanoseconds:
		rd.order, rd.nanos = binary.LittleEndian, true
	case binary.BigEndian.Uint32(hdr[0:]) == magicNanoseconds:
		rd.order, rd.nanos = binary.BigEndian, true
	case binary.LittleEndian.Uint32(hdr[0:]) == 0x0a0d0d0a:
		return nil, ErrPcapNG
	default:
		return nil, errors.New("not a pcap file: unknown magic number")
	}

	if major := rd.order.Uint16(hdr[4:]); major != 2 {
		return nil, fmt.Errorf("unsupported pcap version %d", major)
	}
	// The low 16 bits hold the link type; the upper bits may carry flags.
	rd.linkType = rd.order.Uint32(hdr[20:]) & 0xffff
	switch rd.linkType {
	case linkTypeNull, linkTypeLoop, linkTypeEthernet, linkTypeRaw,
		linkTypeLinuxSLL, linkTypeSLL2, linkTypeIPv4, linkTypeIPv6:
	default:
		return nil, fmt.Errorf("unsupported pcap link type %d", rd.linkType)
	}
	return rd, nil
}

// Next returns the next UDP datagram. It skips other frames, counting them in
// Skipped, and returns io.EOF at the end of the file.
func (r *Reader) Next() (Packet, error) {
	for {
		if _, err := io.ReadFull(r.r, r.header[:]); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return Packet{}, errors.New("pcap file ends in the middle of a record")
			}
			return Packet{}, err
		}
		sec := r.order.Uint32(r.header[0:])
		frac := r.order.Uint32(r.header[4:])
		capLen := r.order.Uint32(r.header[8:])
		origLen := r.order.Uint32(r.header[12:])
		if capLen > maxSnapLen {
			return Packet{}, fmt.Errorf("pcap record length %d is too large", capLen)
		}

		frame := make([]byte, capLen)
		if _, err := io.ReadFull(r.r, frame); err != nil {
			return Packet{}, errors.New("pcap file ends in the middle of a record")
		}

		var ts time.Time
		if r.nanos {
			ts = time.Unix(int64(sec), int64(frac))
		} else {
			ts = time.Unix(int64(sec), int64(frac)*int64(time.Microsecond))
		}

		pkt, err := r.decode(frame)
		if err != nil {
			r.countSkip(err, capLen < origLen)
			continue
		}
		pkt.Time = ts.UTC()
		return pkt, nil
	}
}

// Skipped reports the frames skipped so far.
func (r *Reader) Skipped() SkipCounts {
	return r.skipped
}

// Reasons a frame is skipped.
var (
	errNotUDP    = errors.New("not a UDP datagram")
	errFragment  = errors.New("IP fragment")
	errMalformed = errors.New("malformed frame")
)

func (r *Reader) countSkip(err error, truncated bool) {
	switch {
	case errors.Is(err, errNotUDP):
		r.skipped.NotUDP++
	case errors.Is(err, errFragment):
		r.skipped.Fragments++
	case truncated:
		r.skipped.Truncated++
	default:
		r.skipped.Malformed++
	}
}

// decode strips the link-layer header and decodes the IP and UDP headers.
func (r *Reader) decode(frame []byte) (Packet, error) {
	var ip []byte
	switch r.linkType {
	case linkTypeEthernet:
		if len(frame) < 14 {
			return Packet{}, errMalformed
		}
		etherType := binary.BigEndian.Uint16(frame[12:])
		ip = frame[14:]
		for etherType == etherTypeVLAN || etherType == etherTypeQinQ {
			if len(ip) < 4 {
				return Packet{}, errMalformed
			}
			etherType = binary.BigEndian.Uint16(ip[2:])
			ip = ip[4:]
		}
		if etherType != etherTypeIPv4 && etherType != etherTypeIPv6 {
			return Packet{}, errNotUDP
		}
	case linkTypeLinuxSLL:
		if len(frame) < 16 {
			return Packet{}, errMalformed
		}
		if p := binary.BigEndian.Uint16(frame[14:]); p != etherTypeIPv4 && p != etherTypeIPv6 {
			return Packet{}, errNotUDP
		}
		ip = frame[16:]
	case linkTypeSLL2:
		if len(frame) < 20 {
			return Packet{}, errMalformed
		}
		if p := binary.BigEndian.Uint16(frame[0:]); p != etherTypeIPv4 && p != etherTypeIPv6 {
			return Packet{}, errNotUDP
		}
		ip = frame[20:]
	case linkTypeNull, linkTypeLoop:
		// A 4-byte address family follows; the IP version nibble is enough.
		if len(frame) < 4 {
			return Packet{}, errMalformed
		}
		ip = frame[4:]
	default:
		ip = frame
	}
	return decodeIP(ip)
}

// decodeIP decodes an IPv4 or IPv6 packet carrying UDP.
func decodeIP(b []byte) (Packet, error) {
	if len(b) < 1 {
		return Packet{}, errMalformed
	}
	switch b[0] >> 4 {
	case 4:
		return decodeIPv4(b)
	case 6:
		return decodeIPv6(b)
	default:
		return Packet{}, errNotUDP
	}
}

func decodeIPv4(b []byte) (Packet, error) {
	if len(b) < ipv4HeaderLen {
		return Packet{}, errMalformed
	}
	headerLen := int(b[0]&0x0f) * 4
	totalLen := int(binary.BigEndian.Uint16(b[2:]))
	if headerLen < ipv4HeaderLen || totalLen < headerLen || totalLen > len(b) {
		return Packet{}, errMalformed
	}
	if b[9] != protoUDP {
		return Packet{}, errNotUDP
	}
	// The more-fragments flag, or a nonzero fragment offset.
	if binary.BigEndian.Uint16(b[6:])&0x3fff != 0 {
		return Packet{}, errFragment
	}
	src := netip.AddrFrom4([4]byte(b[12:16]))
	dst := netip.AddrFrom4([4]byte(b[16:20]))
	return decodeUDP(b[headerLen:totalLen], src, dst)
}

// IPv6 extension headers the reader can step over.
const (
	ipv6HopByHop    = 0
	ipv6Routing     = 43
	ipv6Fragment    = 44
	ipv6DestOptions = 60
)

func decodeIPv6(b []byte) (Packet, error) {
	if len(b) < ipv6HeaderLen {
		return Packet{}, errMalformed
	}
	payloadLen := int(binary.BigEndian.Uint16(b[4:]))
	if ipv6HeaderLen+payloadLen > len(b) {
		return Packet{}, errMalformed
	}
	src := netip.AddrFrom16([16]byte(b[8:24]))
	dst := netip.AddrFrom16([16]byte(b[24:40]))

	next := b[6]
	rest := b[ipv6HeaderLen : ipv6HeaderLen+payloadLen]
	for {
		switch next {
		case protoUDP:
			return decodeUDP(rest, src, dst)
		case ipv6Fragment:
			return Packet{}, errFragment
		case ipv6HopByHop, ipv6Routing, ipv6DestOptions:
			if len(rest) < 8 {
				return Packet{}, errMalformed
			}
			extLen := (int(rest[1]) + 1) * 8
			if extLen > len(rest) {
				return Packet{}, errMalformed
			}
			next, rest = rest[0], rest[extLen:]
		default:
			return Packet{}, errNotUDP
		}
	}
}

func decodeUDP(b []byte, src, dst netip.Addr) (Packet, error) {
	if len(b) < udpHeaderLen {
		return Packet{}, errMalformed
	}
	length := int(binary.BigEndian.Uint16(b[4:]))
	if length < udpHeaderLen || length > len(b) {
		return Packet{}, errMalformed
	}
	return Packet{
		Src:     netip.AddrPortFrom(src, binary.BigEndian.Uint16(b[0:])),
		Dst:     netip.AddrPortFrom(dst, binary.BigEndian.Uint16(b[2:])),
		Payload: b[udpHeaderLen:length],
	}, nil
}

// ReadFile reads every UDP datagram in the pcap file at path.
func ReadFile(path string) ([]Packet, SkipCounts, error) {
	f, err := os.Open(path) //nolint:gosec // Reading a file the user named is the point.
	if err != nil {
		return nil, SkipCounts{}, err
	}
	defer func() { _ = f.Close() }()

	r, err := NewReader(bufio.NewReader(f))
	if err != nil {
		return nil, SkipCounts{}, fmt.Errorf("%s: %w", path, err)
	}
	var packets []Packet
	for {
		p, err := r.Next()
		if errors.Is(err, io.EOF) {
			return packets, r.Skipped(), nil
		}
		if err != nil {
			return nil, r.Skipped(), fmt.Errorf("%s: %w", path, err)
		}
		packets = append(packets, p)
	}
}
