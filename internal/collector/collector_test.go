package collector

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/decode"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// sink collects pushed records.
type sink struct {
	mu      sync.Mutex
	batches [][]flow.Record
	pushed  chan struct{}
}

func newSink() *sink { return &sink{pushed: make(chan struct{}, 1000)} }

func (s *sink) Push(records []flow.Record) {
	s.mu.Lock()
	s.batches = append(s.batches, records)
	s.mu.Unlock()
	select {
	case s.pushed <- struct{}{}:
	default:
	}
}

func (s *sink) records() []flow.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []flow.Record
	for _, b := range s.batches {
		out = append(out, b...)
	}
	return out
}

// waitFor waits until the sink holds at least n records.
func (s *sink) waitFor(t *testing.T, n int) []flow.Record {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if r := s.records(); len(r) >= n {
			return r
		}
		select {
		case <-s.pushed:
		case <-deadline:
			t.Fatalf("timed out waiting for %d records; have %d", n, len(s.records()))
		}
	}
}

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// ipfixPacket builds an IPFIX message with a template for source and
// destination IPv4 addresses and a byte count, and n data records.
func ipfixPacket(n int) []byte {
	b := binary.BigEndian.AppendUint16(nil, 10)
	b = binary.BigEndian.AppendUint16(b, 0) // length, set below
	b = binary.BigEndian.AppendUint32(b, uint32(time.Now().Unix()))
	b = binary.BigEndian.AppendUint32(b, 1) // sequence number
	b = binary.BigEndian.AppendUint32(b, 0) // observation domain
	// Template set: ID 256 with three fields.
	b = append(b, 0, 2, 0, 20, 1, 0, 0, 3, 0, 8, 0, 4, 0, 12, 0, 4, 0, 1, 0, 4)
	// Data set.
	b = binary.BigEndian.AppendUint16(b, 256)
	b = binary.BigEndian.AppendUint16(b, uint16(4+12*n))
	for i := range n {
		b = append(b, 192, 0, 2, byte(10+i), 203, 0, 113, 5)
		b = binary.BigEndian.AppendUint32(b, 1000)
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	return b
}

func startCollector(t *testing.T, cfg Config, s flow.Sink) (*Collector, func() error) {
	t.Helper()
	if cfg.Listen == nil {
		cfg.Listen = []string{"127.0.0.1:0"}
	}
	c, err := New(cfg, s, discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	stop := sync.OnceValue(func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Error("Run didn't return after cancel")
			return nil
		}
	})
	t.Cleanup(func() { _ = stop() })
	return c, stop
}

func send(t *testing.T, to netip.AddrPort, packets ...[]byte) {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(to))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	for _, p := range packets {
		if _, err := conn.Write(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCollectorEndToEnd(t *testing.T) {
	s := newSink()
	c, stop := startCollector(t, Config{FlushInterval: 10 * time.Millisecond}, s)
	addrs := c.Addrs()
	if len(addrs) != 1 || addrs[0].Port() == 0 {
		t.Fatalf("Addrs() = %v", addrs)
	}

	ipfix := ipfixPacket(3)
	sflow := []byte{0, 0, 0, 4, 0, 0, 0, 1} // sFlow v4 isn't decoded
	malformed := ipfix[:30]
	unknown := []byte{0, 7, 0, 0}
	send(t, addrs[0], ipfix, sflow, malformed, unknown)

	records := s.waitFor(t, 3)
	r := records[0]
	if r.ExporterAddr != netip.MustParseAddr("127.0.0.1") || r.SrcAddr != netip.MustParseAddr("192.0.2.10") ||
		r.DstAddr != netip.MustParseAddr("203.0.113.5") || r.Bytes != 1000 {
		t.Errorf("record = %+v", r)
	}

	// The counters catch up once the other packets are decoded.
	var e ExporterStats
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap := c.Snapshot()
		if len(snap.Exporters) == 1 {
			e = snap.Exporters[0]
			if e.DecodeErrors == 1 && e.Unsupported == 2 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	want := uint64(len(ipfix) + len(sflow) + len(malformed) + len(unknown))
	if e.Packets != 4 || e.Bytes != want || e.Records != 3 || e.DecodeErrors != 1 || e.Unsupported != 2 {
		t.Errorf("exporter stats = %+v", e)
	}
	// The last packet was the unrecognized one.
	if e.LastError == "" || e.LastErrorAt.IsZero() || e.LastErrorAt.After(time.Now()) {
		t.Errorf("LastError %q at %v", e.LastError, e.LastErrorAt)
	}
	// An unrecognized packet doesn't hide the exporter's protocol.
	if e.Version != decode.IPFIX {
		t.Errorf("Version = %v, want IPFIX", e.Version)
	}
	if e.FirstSeen.IsZero() || e.LastSeen.Before(e.FirstSeen) {
		t.Errorf("FirstSeen %v, LastSeen %v", e.FirstSeen, e.LastSeen)
	}

	if err := stop(); err != nil {
		t.Errorf("Run returned %v", err)
	}
}

// sflowDatagram builds an sFlow v5 datagram from agent 192.0.2.200 with one
// counter sample and one flow sample of an IPv4 UDP packet, sampled 1 in
// 256.
func sflowDatagram() []byte {
	u32 := binary.BigEndian.AppendUint32
	header := []byte{
		0x45, 0, 0, 28, 0, 1, 0, 0, 64, 17, 0, 0, 192, 0, 2, 10, 203, 0, 113, 5, // IPv4
		0x13, 0x88, 0, 53, 0, 8, 0, 0, // UDP 5000 → 53
	}
	record := u32(nil, 1) // raw packet header
	record = u32(record, uint32(16+len(header)))
	record = u32(record, 11) // header protocol: IPv4
	record = u32(record, 90) // frame length
	record = u32(record, 0)  // stripped
	record = u32(record, uint32(len(header)))
	record = append(record, header...)
	sample := u32(nil, 1) // flow sample
	sample = u32(sample, uint32(32+len(record)))
	for _, v := range []uint32{1, 3, 256, 1000, 0, 3, 7, 1} {
		sample = u32(sample, v) // sequence, source, rate, pool, drops, in, out, records
	}
	sample = append(sample, record...)
	counters := u32(nil, 2) // counter sample with no records
	counters = u32(counters, 12)
	counters = u32(counters, 1)
	counters = u32(counters, 3)
	counters = u32(counters, 0)

	b := u32(nil, 5)
	b = u32(b, 1)
	b = append(b, 192, 0, 2, 200)
	for _, v := range []uint32{0, 1, 1000, 2} {
		b = u32(b, v) // sub-agent, sequence, uptime, samples
	}
	b = append(b, counters...)
	return append(b, sample...)
}

func TestCollectorSFlow(t *testing.T) {
	s := newSink()
	c, stop := startCollector(t, Config{FlushInterval: 10 * time.Millisecond}, s)
	send(t, c.Addrs()[0], sflowDatagram())
	records := s.waitFor(t, 1)
	r := records[0]
	// The exporter is the datagram's source, not the agent address in it.
	if r.ExporterAddr != netip.MustParseAddr("127.0.0.1") || r.SrcAddr != netip.MustParseAddr("192.0.2.10") ||
		r.DstAddr != netip.MustParseAddr("203.0.113.5") || r.Protocol != 17 || r.DstPort != 53 ||
		r.Bytes != 90 || r.Packets != 1 || r.SamplingRate != 256 || r.InIf != 3 || r.OutIf != 7 {
		t.Errorf("record = %+v", r)
	}
	if err := stop(); err != nil {
		t.Errorf("Run returned %v", err)
	}
	e := c.Snapshot().Exporters[0]
	if e.Version != decode.SFlow || e.Records != 1 || e.DecodeErrors != 0 || e.Unsupported != 0 {
		t.Errorf("exporter stats = %+v", e)
	}
}

func TestCollectorFlushesOnShutdown(t *testing.T) {
	s := newSink()
	c, stop := startCollector(t, Config{FlushInterval: time.Hour, BatchSize: 1000}, s)
	send(t, c.Addrs()[0], ipfixPacket(2))

	// Wait until the packet is decoded, then stop before any flush.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if snap := c.Snapshot(); len(snap.Exporters) == 1 && snap.Exporters[0].Records == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := len(s.records()); n != 0 {
		t.Fatalf("records were flushed early: %d", n)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if n := len(s.records()); n != 2 {
		t.Errorf("after shutdown the sink has %d records, want 2", n)
	}
}

func TestCollectorBatchSize(t *testing.T) {
	s := newSink()
	c, _ := startCollector(t, Config{FlushInterval: time.Hour, BatchSize: 4}, s)
	send(t, c.Addrs()[0], ipfixPacket(3), ipfixPacket(3))
	s.waitFor(t, 6)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.batches) != 1 || len(s.batches[0]) != 6 {
		t.Errorf("batches = %d, want one batch of 6 once the size was reached", len(s.batches))
	}
}

func TestDispatchLimits(t *testing.T) {
	c, err := New(Config{MaxExporters: 1, QueueLen: 1}, newSink(), discard)
	if err != nil {
		t.Fatal(err)
	}
	// A worker that isn't running, so its queue fills up.
	workers := []*worker{newWorker(c, 0)}
	now := time.Now()
	a := netip.MustParseAddr("192.0.2.1")
	b := netip.MustParseAddr("192.0.2.2")
	for range 3 {
		c.dispatch([]byte{0, 10}, a, now, workers)
	}
	c.dispatch([]byte{0, 10}, b, now, workers)

	snap := c.Snapshot()
	if len(snap.Exporters) != 1 || snap.OverLimitPackets != 1 || snap.QueueDrops != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if e := snap.Exporters[0]; e.Addr != a || e.Packets != 3 || e.Bytes != 6 || e.QueueDrops != 2 {
		t.Errorf("exporter = %+v", e)
	}
	if len(workers[0].queue) != 1 {
		t.Errorf("queue holds %d packets", len(workers[0].queue))
	}
}

func TestWorkerHousekeeping(t *testing.T) {
	c, err := New(Config{IdleTimeout: 10 * time.Minute}, newSink(), discard)
	if err != nil {
		t.Fatal(err)
	}
	w := newWorker(c, 0)
	now := time.Now()
	addr := netip.MustParseAddr("192.0.2.1")
	e := c.exporters.get(addr, now)
	// A data set without its template waits in the session.
	pkt := ipfixPacket(1)
	dataOnly := append(append([]byte(nil), pkt[:16]...), pkt[36:]...)
	binary.BigEndian.PutUint16(dataOnly[2:], uint16(len(dataOnly)))
	w.handle(packet{data: dataOnly, received: now, exporter: e})
	if e.templateMisses.Load() != 1 || w.sessions[addr].Pending() != 1 {
		t.Fatalf("template misses %d", e.templateMisses.Load())
	}

	w.housekeeping(now.Add(decode.DefaultLimits.MaxPendingAge + time.Second))
	if e.droppedSets.Load() != 1 {
		t.Errorf("dropped sets = %d, want 1", e.droppedSets.Load())
	}
	if len(w.sessions) != 1 {
		t.Errorf("session forgotten too early")
	}

	// Forgetting an idle exporter counts the data sets still waiting.
	w.handle(packet{data: dataOnly, received: now, exporter: e})
	w.housekeeping(now.Add(time.Hour))
	if len(w.sessions) != 0 {
		t.Errorf("idle session kept")
	}
	if e.droppedSets.Load() != 2 {
		t.Errorf("dropped sets = %d, want 2", e.droppedSets.Load())
	}
}

func TestExporterTable(t *testing.T) {
	tbl := newExporterTable(10)
	now := time.Now()
	a := tbl.get(netip.MustParseAddr("192.0.2.1"), now)
	b := tbl.get(netip.MustParseAddr("192.0.2.2"), now.Add(-2*time.Hour))
	b.lastSeen.Store(now.Add(-2 * time.Hour).UnixNano())

	a.packets.Store(100)
	tbl.updateRates(10 * time.Second)
	if got := a.stats().PacketRate; got != 10 {
		t.Errorf("first rate = %v, want 10", got)
	}
	a.packets.Store(100)
	tbl.updateRates(10 * time.Second)
	if got := a.stats().PacketRate; got <= 0 || got >= 10 {
		t.Errorf("rate after an idle interval = %v, want between 0 and 10", got)
	}

	tbl.prune(now.Add(-time.Hour))
	snap := tbl.snapshot()
	if len(snap) != 1 || snap[0].Addr != a.addr {
		t.Errorf("after prune: %+v", snap)
	}
	tbl.updateRates(0) // no-op
}

func TestNewAndRunErrors(t *testing.T) {
	if _, err := New(Config{}, nil, nil); err == nil {
		t.Error("New accepted a nil sink")
	}
	if _, err := New(Config{Listen: []string{"2055"}}, newSink(), nil); err == nil {
		t.Error("New accepted an address without a port")
	}

	c, err := New(Config{Listen: []string{"127.0.0.1:0", "127.0.0.1:0"}}, newSink(), discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.cfg.Workers < 1 || c.cfg.BatchSize != 1000 || c.cfg.IdleTimeout != time.Hour {
		t.Errorf("defaults not applied: %+v", c.cfg)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// Run listens by itself, and returns promptly when ctx is done.
	if err := c.Run(ctx); err != nil {
		t.Errorf("Run = %v", err)
	}
	if err := c.Run(ctx); err == nil {
		t.Error("second Run succeeded")
	}

	// A port in use fails in Listen.
	first, _ := startCollector(t, Config{}, newSink())
	busy, err := New(Config{Listen: []string{first.Addrs()[0].String()}}, newSink(), discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := busy.Listen(); err == nil {
		t.Error("Listen on a port in use succeeded")
	}
	// Run can be retried after it fails to listen.
	for range 2 {
		if err := busy.Run(t.Context()); err == nil || strings.Contains(err.Error(), "twice") {
			t.Errorf("Run on a port in use = %v", err)
		}
	}
}

func TestExporterNoteError(t *testing.T) {
	var e exporter
	if s := e.stats(); s.LastError != "" || !s.LastErrorAt.IsZero() {
		t.Fatalf("new exporter: LastError %q at %v", s.LastError, s.LastErrorAt)
	}
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e.noteError("first", t0)
	// The same problem again within a second keeps the first time.
	e.noteError("first", t0.Add(500*time.Millisecond))
	if s := e.stats(); s.LastError != "first" || !s.LastErrorAt.Equal(t0) {
		t.Errorf("LastError %q at %v, want first at %v", s.LastError, s.LastErrorAt, t0)
	}
	// A different problem replaces it right away.
	e.noteError("second", t0.Add(600*time.Millisecond))
	if s := e.stats(); s.LastError != "second" || !s.LastErrorAt.Equal(t0.Add(600*time.Millisecond)) {
		t.Errorf("LastError %q at %v, want second", s.LastError, s.LastErrorAt)
	}
	// And the same one later updates the time.
	e.noteError("second", t0.Add(2*time.Second))
	if s := e.stats(); !s.LastErrorAt.Equal(t0.Add(2 * time.Second)) {
		t.Errorf("LastErrorAt %v, want %v", s.LastErrorAt, t0.Add(2*time.Second))
	}
}
