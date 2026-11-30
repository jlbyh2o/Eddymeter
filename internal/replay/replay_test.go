package replay

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/capture"
)

// listen returns a UDP socket for a fake collector and a socket connected to it.
func listen(t *testing.T) (collector *net.UDPConn, conn *net.UDPConn) {
	t.Helper()
	collector, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = collector.Close() })
	conn, err = net.DialUDP("udp", nil, collector.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return collector, conn
}

func receive(t *testing.T, collector *net.UDPConn, n int) [][]byte {
	t.Helper()
	var got [][]byte
	buf := make([]byte, 65535)
	for range n {
		_ = collector.SetReadDeadline(time.Now().Add(5 * time.Second))
		k, _, err := collector.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("after %d packets: %v", len(got), err)
		}
		got = append(got, bytes.Clone(buf[:k]))
	}
	return got
}

func testPackets() []capture.Packet {
	start := time.Unix(exportSecs, 0)
	src := netip.AddrPortFrom(exporter, 2055)
	dst := netip.MustParseAddrPort("192.0.2.2:2055")
	return []capture.Packet{
		{Time: start, Src: src, Dst: dst, Payload: ipfixHeader(0).set(2, ipfixTemplate).finish()},
		{Time: start.Add(50 * time.Millisecond), Src: src, Dst: dst, Payload: ipfixHeader(0).set(256, ipfixData).finish()},
		{Time: start.Add(100 * time.Millisecond), Src: src, Dst: dst, Payload: []byte("unknown format")},
	}
}

func TestPlayVerbatim(t *testing.T) {
	collector, conn := listen(t)
	packets := testPackets()
	originals := make([][]byte, len(packets))
	for i, p := range packets {
		originals[i] = bytes.Clone(p.Payload)
	}

	stats, err := Play(context.Background(), conn, packets, Options{Loops: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := Stats{Packets: 6, Loops: 2}
	for _, p := range originals {
		want.Bytes += 2 * len(p)
	}
	if stats != want {
		t.Errorf("stats = %+v, want %+v", stats, want)
	}
	for i, got := range receive(t, collector, 6) {
		if !bytes.Equal(got, originals[i%3]) {
			t.Errorf("packet %d differs from the original", i)
		}
	}
	for i, p := range packets {
		if !bytes.Equal(p.Payload, originals[i]) {
			t.Errorf("Play modified input packet %d", i)
		}
	}
}

func TestPlayRetime(t *testing.T) {
	collector, conn := listen(t)
	packets := testPackets()
	// Send the data before its template; Play learns templates up front.
	packets[0], packets[1] = packets[1], packets[0]

	stats, err := Play(context.Background(), conn, packets, Options{Retime: true, Loops: 1})
	if err != nil {
		t.Fatal(err)
	}
	if stats.NotRetimed != 1 {
		t.Errorf("NotRetimed = %d, want 1", stats.NotRetimed)
	}

	got := receive(t, collector, 3)
	now := time.Now().Unix()
	if export := int64(binary.BigEndian.Uint32(got[0][4:])); export < now-2 || export > now+2 {
		t.Errorf("export time = %d, want about %d", export, now)
	}
	boot := int64(binary.BigEndian.Uint64(got[0][ipfixHeaderLen+setHeaderLen+4:]))
	wantBoot := (bootMillis/1000 + now - exportSecs) * 1000
	if diff := boot - wantBoot; diff < -2000 || diff > 2000 {
		t.Errorf("systemInitTimeMilliseconds = %d, want about %d", boot, wantBoot)
	}
	if !bytes.Equal(got[2], []byte("unknown format")) {
		t.Errorf("unknown packet changed: %q", got[2])
	}
}

func TestPlayPacing(t *testing.T) {
	_, conn := listen(t)
	packets := testPackets()

	start := time.Now()
	// 100 ms of traffic at double speed takes about 50 ms.
	if _, err := Play(context.Background(), conn, packets, Options{Speed: 2, Loops: 1}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 45*time.Millisecond {
		t.Errorf("replay took %v, want at least 50ms", elapsed)
	}
}

func TestPlayCancel(t *testing.T) {
	_, conn := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	stats, err := Play(ctx, conn, testPackets(), Options{
		Speed: 1,
		OnSend: func(s Stats) {
			if s.Packets == 4 {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if stats.Packets != 4 || stats.Loops != 1 {
		t.Errorf("stats = %+v, want 4 packets and 1 loop", stats)
	}
}

func TestPlayNothingListening(t *testing.T) {
	collector, conn := listen(t)
	_ = collector.Close()

	stats, err := Play(context.Background(), conn, testPackets(), Options{Loops: 3})
	if err != nil {
		t.Fatalf("Play stopped: %v", err)
	}
	if stats.Packets+stats.Refused != 9 {
		t.Errorf("stats = %+v, want 9 packets sent or refused", stats)
	}
}

func TestPlayEmpty(t *testing.T) {
	_, conn := listen(t)
	if _, err := Play(context.Background(), conn, nil, Options{}); err == nil {
		t.Error("no error for an empty capture")
	}
}
