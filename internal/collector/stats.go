package collector

import (
	"math"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/decode"
)

// ExporterStats describes the packets received from one exporter.
type ExporterStats struct {
	// Addr is the exporter's source address. IPv4 exporters are reported as
	// IPv4 even when received on a dual-stack socket.
	Addr netip.Addr
	// Version is the export protocol of the exporter's latest packet.
	Version decode.Version
	// FirstSeen and LastSeen are when the first and latest packets arrived.
	FirstSeen time.Time
	LastSeen  time.Time

	// Packets and Bytes count the UDP datagrams received and their payload
	// size, including packets that were dropped or failed to decode.
	Packets uint64
	Bytes   uint64
	// PacketRate is packets per second, smoothed over about a minute. It is
	// updated every few seconds while the collector runs.
	PacketRate float64

	// Records is the number of flow records decoded.
	Records uint64
	// DecodeErrors counts malformed packets.
	DecodeErrors uint64
	// Unsupported counts packets from protocols or versions that aren't
	// decoded, such as sFlow v4.
	Unsupported uint64
	// TemplateMisses counts NetFlow v9 and IPFIX data sets that arrived
	// before their template. They are kept briefly and decoded when the
	// template arrives; DroppedSets counts the ones that never were.
	TemplateMisses uint64
	DroppedSets    uint64
	// RejectedTemplates counts NetFlow v9 and IPFIX templates that were
	// ignored: the exporter sent too many, or used invalid template IDs.
	RejectedTemplates uint64
	// QueueDrops counts packets dropped because decoding fell behind.
	QueueDrops uint64

	// LastError describes the latest problem with the exporter's packets:
	// a packet that failed to decode or isn't supported, rejected
	// templates, dropped data sets, or packets dropped because decoding
	// fell behind. It is empty if there has been none. LastErrorAt is when
	// it happened.
	LastError   string
	LastErrorAt time.Time
}

// Snapshot is a point-in-time copy of the collector's counters.
type Snapshot struct {
	// Exporters lists every exporter seen recently, sorted by address.
	// Exporters that send nothing for the collector's IdleTimeout are
	// forgotten.
	Exporters []ExporterStats
	// OverLimitPackets counts packets dropped because they came from a new
	// exporter while MaxExporters exporters were already being tracked.
	OverLimitPackets uint64
	// QueueDrops counts packets dropped because decoding fell behind, across
	// all exporters.
	QueueDrops uint64
}

// exporter holds one exporter's live counters. Fields are updated
// concurrently by the read loops and workers.
type exporter struct {
	addr      netip.Addr
	firstSeen time.Time

	lastSeen       atomic.Int64 // Unix nanoseconds
	version        atomic.Uint32
	packets        atomic.Uint64
	bytes          atomic.Uint64
	records        atomic.Uint64
	decodeErrors   atomic.Uint64
	unsupported    atomic.Uint64
	templateMisses atomic.Uint64
	droppedSets    atomic.Uint64
	rejected       atomic.Uint64
	queueDrops     atomic.Uint64
	rate           atomic.Uint64 // math.Float64bits of packets per second
	lastError      atomic.Pointer[exporterError]

	// Used only by the rate updater.
	ratePackets uint64
	rateSet     bool
}

// exporterError is an exporter's latest problem, for ExporterStats.LastError.
type exporterError struct {
	message string
	at      time.Time
}

// minErrorInterval is how often an exporter's latest problem is replaced,
// so a flood of bad packets doesn't build and store a message for each one.
const minErrorInterval = time.Second

// noteError records the message returned by message as the exporter's
// latest problem, unless one was recorded less than minErrorInterval
// before. message is called only when it is recorded.
func (e *exporter) noteError(at time.Time, message func() string) {
	if last := e.lastError.Load(); last != nil && at.Sub(last.at) < minErrorInterval && at.Sub(last.at) >= 0 {
		return
	}
	e.lastError.Store(&exporterError{message: message(), at: at.UTC()})
}

// constMessage returns a function that returns msg, for noteError.
func constMessage(msg string) func() string { return func() string { return msg } }

func (e *exporter) stats() ExporterStats {
	version := e.version.Load()
	if version > math.MaxUint16 {
		version = 0
	}
	var lastError string
	var lastErrorAt time.Time
	if le := e.lastError.Load(); le != nil {
		lastError, lastErrorAt = le.message, le.at
	}
	return ExporterStats{
		Addr:           e.addr,
		Version:        decode.Version(version),
		FirstSeen:      e.firstSeen,
		LastSeen:       time.Unix(0, e.lastSeen.Load()).UTC(),
		Packets:        e.packets.Load(),
		Bytes:          e.bytes.Load(),
		PacketRate:     math.Float64frombits(e.rate.Load()),
		Records:        e.records.Load(),
		DecodeErrors:   e.decodeErrors.Load(),
		Unsupported:    e.unsupported.Load(),
		TemplateMisses: e.templateMisses.Load(),
		DroppedSets:    e.droppedSets.Load(),
		QueueDrops:     e.queueDrops.Load(),

		RejectedTemplates: e.rejected.Load(),
		LastError:         lastError,
		LastErrorAt:       lastErrorAt,
	}
}

// exporterTable tracks the exporters seen recently, up to a limit.
type exporterTable struct {
	mu  sync.RWMutex
	m   map[netip.Addr]*exporter
	max int
}

func newExporterTable(maxExporters int) *exporterTable {
	return &exporterTable{m: make(map[netip.Addr]*exporter), max: maxExporters}
}

// get returns the exporter at addr, adding it if there is room, and marks
// it as seen now. It returns nil if the table is full. Marking it under the
// lock keeps prune from forgetting an exporter that is sending.
func (t *exporterTable) get(addr netip.Addr, now time.Time) *exporter {
	t.mu.RLock()
	e := t.m[addr]
	if e != nil {
		e.lastSeen.Store(now.UnixNano())
	}
	t.mu.RUnlock()
	if e != nil {
		return e
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if e = t.m[addr]; e != nil {
		e.lastSeen.Store(now.UnixNano())
		return e
	}
	if len(t.m) >= t.max {
		return nil
	}
	e = &exporter{addr: addr, firstSeen: now}
	e.lastSeen.Store(now.UnixNano())
	t.m[addr] = e
	return e
}

// lookup returns the exporter at addr, or nil if it isn't tracked.
func (t *exporterTable) lookup(addr netip.Addr) *exporter {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.m[addr]
}

// list returns the tracked exporters.
func (t *exporterTable) list() []*exporter {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]*exporter, 0, len(t.m))
	for _, e := range t.m {
		out = append(out, e)
	}
	return out
}

// snapshot returns every exporter's counters, sorted by address.
func (t *exporterTable) snapshot() []ExporterStats {
	list := t.list()
	out := make([]ExporterStats, len(list))
	for i, e := range list {
		out[i] = e.stats()
	}
	slices.SortFunc(out, func(a, b ExporterStats) int { return a.Addr.Compare(b.Addr) })
	return out
}

// prune forgets exporters that have sent nothing since before cutoff.
func (t *exporterTable) prune(cutoff time.Time) {
	c := cutoff.UnixNano()
	t.mu.Lock()
	defer t.mu.Unlock()
	for addr, e := range t.m {
		if e.lastSeen.Load() < c {
			delete(t.m, addr)
		}
	}
}

// rateWindow is the time constant of the smoothed packet rate.
const rateWindow = time.Minute

// updateRates recomputes each exporter's smoothed packet rate from the
// packets received in the elapsed interval. Only one goroutine may call it.
func (t *exporterTable) updateRates(elapsed time.Duration) {
	if elapsed <= 0 {
		return
	}
	alpha := 1 - math.Exp(-elapsed.Seconds()/rateWindow.Seconds())
	for _, e := range t.list() {
		packets := e.packets.Load()
		current := float64(packets-e.ratePackets) / elapsed.Seconds()
		e.ratePackets = packets
		if !e.rateSet {
			// The first interval has no history to smooth with.
			e.rateSet = true
			e.rate.Store(math.Float64bits(current))
			continue
		}
		rate := math.Float64frombits(e.rate.Load())
		e.rate.Store(math.Float64bits(rate + alpha*(current-rate)))
	}
}
