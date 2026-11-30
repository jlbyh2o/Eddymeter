package main

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/capture"
)

func packet(src string, dstPort uint16, payload ...byte) capture.Packet {
	return capture.Packet{
		Time:    time.Unix(1796070295, 0),
		Src:     netip.MustParseAddrPort(src),
		Dst:     netip.AddrPortFrom(netip.MustParseAddr("192.0.2.100"), dstPort),
		Payload: payload,
	}
}

func TestSelectPackets(t *testing.T) {
	packets := []capture.Packet{
		packet("192.0.2.1:2055", 2055, 0, 10, 0, 16),
		packet("192.0.2.1:6343", 6343, 0, 0, 0, 5),
		packet("[::ffff:192.0.2.2]:2055", 2055, 0, 9, 0, 1),
	}

	if _, err := selectPackets(packets, "", 0); err == nil || !strings.Contains(err.Error(), "192.0.2.1, 192.0.2.2") {
		t.Errorf("two exporters, no filter: err = %v, want a list of exporters", err)
	}

	got, err := selectPackets(packets, "192.0.2.1", 0)
	if err != nil || len(got) != 2 {
		t.Errorf("exporter filter: got %d packets, err %v; want 2", len(got), err)
	}
	got, err = selectPackets(packets, "192.0.2.2", 0)
	if err != nil || len(got) != 1 {
		t.Errorf("mapped exporter filter: got %d packets, err %v; want 1", len(got), err)
	}
	got, err = selectPackets(packets, "192.0.2.1", 6343)
	if err != nil || len(got) != 1 {
		t.Errorf("exporter and port filter: got %d packets, err %v; want 1", len(got), err)
	}

	for _, bad := range []struct {
		exporter string
		port     int
	}{{"192.0.2.9", 0}, {"not-an-ip", 0}, {"192.0.2.1", 70000}} {
		if _, err := selectPackets(packets, bad.exporter, bad.port); err == nil {
			t.Errorf("selectPackets(%q, %d): no error", bad.exporter, bad.port)
		}
	}
}

func TestSummarize(t *testing.T) {
	packets := []capture.Packet{
		packet("192.0.2.1:2055", 2055, 0, 10, 0, 16),
		packet("192.0.2.1:2055", 2055, 0, 10, 0, 16),
		packet("192.0.2.2:2055", 2055, 0, 9, 0, 1),
	}
	packets[2].Time = packets[2].Time.Add(90 * time.Second)

	var out strings.Builder
	if err := summarize(&out, packets, capture.SkipCounts{NotUDP: 3}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"3 UDP datagrams (3 other frames skipped",
		"Duration: 1m30s",
		"192.0.2.1  2055     IPFIX       2        8",
		"192.0.2.2  2055     NetFlow v9  1        4",
		"more than one exporter",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("summary is missing %q:\n%s", want, out.String())
		}
	}
}
