package capture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var (
	v4Packet = Packet{
		Time:    time.Date(2026, 11, 30, 12, 0, 0, 123456789, time.UTC),
		Src:     netip.MustParseAddrPort("192.0.2.1:2055"),
		Dst:     netip.MustParseAddrPort("192.0.2.2:2055"),
		Payload: []byte("an IPFIX message"),
	}
	v6Packet = Packet{
		Time:    time.Date(2026, 11, 30, 12, 0, 1, 0, time.UTC),
		Src:     netip.MustParseAddrPort("[2001:db8::1]:4739"),
		Dst:     netip.MustParseAddrPort("[2001:db8::2]:4739"),
		Payload: []byte("odd-length payload"),
	}
)

func TestRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Packet{v4Packet, v6Packet} {
		if err := w.Write(p); err != nil {
			t.Fatal(err)
		}
	}

	r, err := NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []Packet{v4Packet, v6Packet} {
		got, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		assertPacket(t, got, want)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("Next at end = %v, want io.EOF", err)
	}
}

func TestWriteMixedFamilies(t *testing.T) {
	// A dual-stack socket reports IPv4 senders as IPv4-mapped addresses and
	// its own address as [::].
	p := v4Packet
	p.Src = netip.AddrPortFrom(netip.AddrFrom16(p.Src.Addr().As16()), p.Src.Port())
	p.Dst = netip.MustParseAddrPort("[::]:2055")

	got := roundTrip(t, p)
	if got.Src != v4Packet.Src {
		t.Errorf("Src = %v, want %v", got.Src, v4Packet.Src)
	}
	if want := netip.MustParseAddrPort("0.0.0.0:2055"); got.Dst != want {
		t.Errorf("Dst = %v, want %v", got.Dst, want)
	}
}

func TestChecksums(t *testing.T) {
	for _, p := range []Packet{v4Packet, v6Packet} {
		frame := rawFrame(t, p)
		src, dst := p.Src.Addr(), p.Dst.Addr()
		udp := frame[ipv6HeaderLen:]
		if src.Is4() {
			if sum := fold(onesSum(0, frame[:ipv4HeaderLen])); sum != 0xffff {
				t.Errorf("IPv4 header checksum doesn't verify: sum %#x", sum)
			}
			udp = frame[ipv4HeaderLen:]
		}
		// Summing over a datagram with a correct checksum gives all ones.
		sum := onesSum(0, src.AsSlice())
		sum = onesSum(sum, dst.AsSlice())
		sum += protoUDP + uint32(len(udp))
		if got := fold(onesSum(sum, udp)); got != 0xffff {
			t.Errorf("%v: UDP checksum doesn't verify: sum %#x", src, got)
		}
	}
}

func TestLinkTypes(t *testing.T) {
	ip4 := rawFrame(t, v4Packet)
	ip6 := rawFrame(t, v6Packet)

	ethernet := func(etherType uint16, vlans int, ip []byte) []byte {
		b := make([]byte, 12, 64)
		for range vlans {
			b = binary.BigEndian.AppendUint16(b, etherTypeVLAN)
			b = binary.BigEndian.AppendUint16(b, 20) // VLAN ID
		}
		b = binary.BigEndian.AppendUint16(b, etherType)
		b = append(b, ip...)
		// Ethernet pads short frames; the reader must use the IP length.
		return append(b, 0, 0, 0, 0)
	}
	sll := func(ip []byte) []byte {
		b := make([]byte, 14, 64)
		b = binary.BigEndian.AppendUint16(b, etherTypeIPv6)
		return append(b, ip...)
	}
	sll2 := func(ip []byte) []byte {
		b := binary.BigEndian.AppendUint16(nil, etherTypeIPv4)
		b = append(b, make([]byte, 18)...)
		return append(b, ip...)
	}
	null := func(ip []byte) []byte {
		return append([]byte{2, 0, 0, 0}, ip...)
	}

	tests := []struct {
		name     string
		linkType uint32
		frame    []byte
		want     Packet
	}{
		{"ethernet", linkTypeEthernet, ethernet(etherTypeIPv4, 0, ip4), v4Packet},
		{"ethernet with VLAN tags", linkTypeEthernet, ethernet(etherTypeIPv6, 2, ip6), v6Packet},
		{"linux cooked", linkTypeLinuxSLL, sll(ip6), v6Packet},
		{"linux cooked v2", linkTypeSLL2, sll2(ip4), v4Packet},
		{"BSD loopback", linkTypeNull, null(ip4), v4Packet},
		{"raw IPv6", linkTypeIPv6, ip6, v6Packet},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
				file := pcapFile(order, tc.linkType, [][]byte{tc.frame}, 0)
				r, err := NewReader(bytes.NewReader(file))
				if err != nil {
					t.Fatal(err)
				}
				got, err := r.Next()
				if err != nil {
					t.Fatal(err)
				}
				// pcapFile stamps every frame with v4Packet's time, to
				// the microsecond.
				want := tc.want
				want.Time = v4Packet.Time.Truncate(time.Microsecond)
				assertPacket(t, got, want)
			}
		})
	}
}

func TestSkips(t *testing.T) {
	ip4 := rawFrame(t, v4Packet)

	tcp := bytes.Clone(ip4)
	tcp[9] = 6

	fragment := bytes.Clone(ip4)
	fragment[6] = 0x20 // more fragments

	malformed := bytes.Clone(ip4)
	malformed[ipv4HeaderLen+5] = 0xff // UDP length beyond the packet

	arp := make([]byte, 14+28)
	binary.BigEndian.PutUint16(arp[12:], 0x0806)

	frames := [][]byte{tcp, fragment, malformed, ip4[:30], ip4}
	file := pcapFile(binary.LittleEndian, linkTypeRaw, frames, 3)
	r, err := NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	assertPacket(t, got, Packet{
		Time: v4Packet.Time.Truncate(time.Microsecond), Src: v4Packet.Src, Dst: v4Packet.Dst, Payload: v4Packet.Payload,
	})
	want := SkipCounts{NotUDP: 1, Fragments: 1, Malformed: 1, Truncated: 1}
	if s := r.Skipped(); s != want {
		t.Errorf("Skipped() = %+v, want %+v", s, want)
	}

	eth := pcapFile(binary.LittleEndian, linkTypeEthernet, [][]byte{arp}, -1)
	r, err = NewReader(bytes.NewReader(eth))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("Next = %v, want io.EOF", err)
	}
	if s := r.Skipped(); s.NotUDP != 1 {
		t.Errorf("ARP frame not counted as NotUDP: %+v", s)
	}
}

func TestReaderErrors(t *testing.T) {
	pcapng := []byte{0x0a, 0x0d, 0x0d, 0x0a, 28, 0, 0, 0, 0x4d, 0x3c, 0x2b, 0x1a}
	pcapng = append(pcapng, make([]byte, 12)...)
	if _, err := NewReader(bytes.NewReader(pcapng)); !errors.Is(err, ErrPcapNG) {
		t.Errorf("pcapng: err = %v, want ErrPcapNG", err)
	}
	if _, err := NewReader(bytes.NewReader([]byte("short"))); err == nil {
		t.Error("short file: no error")
	}
	if _, err := NewReader(bytes.NewReader(make([]byte, 24))); err == nil {
		t.Error("bad magic: no error")
	}
	wifi := pcapFile(binary.LittleEndian, 105, nil, -1)
	if _, err := NewReader(bytes.NewReader(wifi)); err == nil {
		t.Error("unsupported link type: no error")
	}

	cut := pcapFile(binary.LittleEndian, linkTypeRaw, [][]byte{rawFrame(t, v4Packet)}, -1)
	r, err := NewReader(bytes.NewReader(cut[:len(cut)-5]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); err == nil || errors.Is(err, io.EOF) {
		t.Errorf("file cut mid-record: err = %v, want a non-EOF error", err)
	}
}

func TestReadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flows.pcap")
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(v4Packet); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	packets, skipped, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(packets) != 1 || skipped.Total() != 0 {
		t.Fatalf("got %d packets and %+v skipped, want 1 and none", len(packets), skipped)
	}
	assertPacket(t, packets[0], v4Packet)

	if _, _, err := ReadFile(filepath.Join(t.TempDir(), "missing.pcap")); err == nil {
		t.Error("missing file: no error")
	}
}

func FuzzReader(f *testing.F) {
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		f.Fatal(err)
	}
	_ = w.Write(v4Packet)
	_ = w.Write(v6Packet)
	f.Add(buf.Bytes())
	f.Add(pcapFile(binary.BigEndian, linkTypeEthernet, [][]byte{make([]byte, 60)}, -1))

	f.Fuzz(func(_ *testing.T, data []byte) {
		r, err := NewReader(bytes.NewReader(data))
		if err != nil {
			return
		}
		for {
			if _, err := r.Next(); err != nil {
				return
			}
		}
	})
}

// roundTrip writes p and reads it back.
func roundTrip(t *testing.T, p Packet) Packet {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(p); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// rawFrame returns the IP packet the Writer builds for p.
func rawFrame(t *testing.T, p Packet) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(p); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()[fileHeaderLen+recordHeaderLen:]
}

// pcapFile builds a microsecond-resolution pcap file. If truncate is a valid
// index, that frame is recorded as cut short by the snapshot length.
func pcapFile(order binary.AppendByteOrder, linkType uint32, frames [][]byte, truncate int) []byte {
	b := order.AppendUint32(nil, magicMicroseconds)
	b = order.AppendUint16(b, 2)
	b = order.AppendUint16(b, 4)
	b = append(b, make([]byte, 8)...)
	b = order.AppendUint32(b, 65535)
	b = order.AppendUint32(b, linkType)

	ts := v4Packet.Time
	for i, frame := range frames {
		b = order.AppendUint32(b, uint32(ts.Unix()))
		b = order.AppendUint32(b, uint32(ts.Nanosecond()/1000))
		b = order.AppendUint32(b, uint32(len(frame)))
		orig := len(frame)
		if i == truncate {
			orig += 100
		}
		b = order.AppendUint32(b, uint32(orig))
		b = append(b, frame...)
	}
	return b
}

func assertPacket(t *testing.T, got, want Packet) {
	t.Helper()
	if !got.Time.Equal(want.Time) {
		t.Errorf("Time = %v, want %v", got.Time, want.Time)
	}
	if got.Src != want.Src || got.Dst != want.Dst {
		t.Errorf("addresses = %v -> %v, want %v -> %v", got.Src, got.Dst, want.Src, want.Dst)
	}
	if !bytes.Equal(got.Payload, want.Payload) {
		t.Errorf("Payload = %q, want %q", got.Payload, want.Payload)
	}
}
