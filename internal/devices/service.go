package devices

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/collector"
	"github.com/jlbyh2o/Eddymeter/internal/ingest"
)

// StatsSource reports the collector's live per-exporter counters.
// *collector.Collector implements it.
type StatsSource interface {
	Snapshot() collector.Snapshot
}

// Default Options values.
const (
	DefaultSyncInterval = 30 * time.Second
	// DefaultMaxPending is the most exporters waiting to be recorded at once.
	DefaultMaxPending = 1024
)

// Options configures a Service. Zero fields take their defaults.
type Options struct {
	// Store persists devices. It is required.
	Store Store
	// Logger receives sync errors. The default is slog.Default().
	Logger *slog.Logger
	// SyncInterval is how often the collector's counters are saved: last
	// seen times, protocols, and rates. New exporters are recorded right
	// away. The default is DefaultSyncInterval.
	SyncInterval time.Duration
	// MaxPending bounds the new exporters waiting to be recorded; more are
	// ignored until there is room. The default is DefaultMaxPending.
	MaxPending int
	// Now returns the current time. The default is time.Now.
	Now func() time.Time
}

// Service manages devices and implements ingest.DeviceTable for the device
// gate.
//
// Call Load before passing flows through the gate, set the collector with
// SetStatsSource, and run Run in the background.
type Service struct {
	store        Store
	log          *slog.Logger
	syncInterval time.Duration
	maxPending   int
	now          func() time.Time

	// table is the gate's copy of every device's status, replaced as a
	// whole whenever it changes. tableMu serializes the replacements.
	table   atomic.Pointer[map[netip.Addr]tableEntry]
	tableMu sync.Mutex
	// names are the approved devices' names, published with the table.
	names atomic.Pointer[NameSnapshot]

	stats atomic.Pointer[StatsSource]

	// discovered holds new exporters reported by the gate that haven't
	// been recorded yet; wake tells Run to record them.
	mu         sync.Mutex
	discovered map[netip.Addr]struct{}
	// flowRates are the latest measured flow records per second; lastSync
	// holds the counters they were measured from.
	flowRates map[netip.Addr]float64
	lastSync  map[netip.Addr]recordCount
	wake      chan struct{}
}

type tableEntry struct {
	id            uint32
	status        ingest.ExporterStatus
	name          string
	directionFrom DirectionFrom
}

type recordCount struct {
	records uint64
	at      time.Time
}

var _ ingest.DeviceTable = (*Service)(nil)

// New returns a Service. Call Load before using it.
func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.SyncInterval <= 0 {
		opts.SyncInterval = DefaultSyncInterval
	}
	if opts.MaxPending <= 0 {
		opts.MaxPending = DefaultMaxPending
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Service{
		store:        opts.Store,
		log:          opts.Logger.With(slog.String("component", "devices")),
		syncInterval: opts.SyncInterval,
		maxPending:   opts.MaxPending,
		now:          opts.Now,
		discovered:   map[netip.Addr]struct{}{},
		flowRates:    map[netip.Addr]float64{},
		lastSync:     map[netip.Addr]recordCount{},
		wake:         make(chan struct{}, 1),
	}
	s.table.Store(&map[netip.Addr]tableEntry{})
	s.names.Store(newNameSnapshot(0, nil))
	return s
}

// SetStatsSource sets where live exporter counters come from, normally the
// collector. Until it is set, devices are listed without live counters and
// Run records only exporters reported by the gate.
func (s *Service) SetStatsSource(src StatsSource) {
	s.stats.Store(&src)
}

func (s *Service) snapshot() (collector.Snapshot, bool) {
	src := s.stats.Load()
	if src == nil || *src == nil {
		return collector.Snapshot{}, false
	}
	return (*src).Snapshot(), true
}

// Load reads the devices from the store into memory.
func (s *Service) Load(ctx context.Context) error {
	s.tableMu.Lock()
	defer s.tableMu.Unlock()
	devices, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	table := make(map[netip.Addr]tableEntry, len(devices))
	for _, d := range devices {
		table[d.Addr] = entryFor(d)
	}
	s.table.Store(&table)
	s.publishNamesLocked(table)
	return nil
}

func entryFor(d Device) tableEntry {
	e := tableEntry{id: d.ID, status: ingest.ExporterPending, name: d.Name, directionFrom: d.DirectionFrom}
	switch d.Status {
	case StatusApproved:
		e.status = ingest.ExporterApproved
	case StatusIgnored:
		e.status = ingest.ExporterIgnored
	}
	if !e.directionFrom.Valid() {
		e.directionFrom = DirectionFromInterfaces
	}
	return e
}

// patchTableLocked applies one device's change to the in-memory table, so
// the gate sees it right away. A deleted device is passed with deleted set.
// The caller holds tableMu, and held it while writing the change to the
// store, so concurrent changes are applied in the order they were stored.
func (s *Service) patchTableLocked(d Device, deleted bool) {
	table := maps.Clone(*s.table.Load())
	if deleted {
		// The address may already belong to a newer device, if the exporter
		// was recorded again in the meantime.
		if table[d.Addr].id == d.ID {
			delete(table, d.Addr)
		}
	} else {
		table[d.Addr] = entryFor(d)
	}
	s.table.Store(&table)
	s.publishNamesLocked(table)
}

// LookupExporter implements ingest.DeviceTable.
func (s *Service) LookupExporter(addr netip.Addr) (uint32, ingest.ExporterStatus) {
	e, ok := (*s.table.Load())[normalizeAddr(addr)]
	switch {
	case !ok:
		return 0, ingest.ExporterUnknown
	case e.status != ingest.ExporterApproved:
		return 0, e.status
	}
	return e.id, e.status
}

// ExporterDiscovered implements ingest.DeviceTable. It queues the exporter
// to be recorded as pending by Run and returns without waiting.
func (s *Service) ExporterDiscovered(addr netip.Addr) {
	addr = normalizeAddr(addr)
	s.mu.Lock()
	_, queued := s.discovered[addr]
	if !queued && len(s.discovered) < s.maxPending {
		s.discovered[addr] = struct{}{}
	} else {
		queued = true
	}
	s.mu.Unlock()
	if !queued {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// finalSyncTimeout bounds the sync Run makes when it stops.
const finalSyncTimeout = 5 * time.Second

// Run records new exporters as they are reported and saves the collector's
// counters every sync interval, until ctx is canceled. It then saves the
// counters one last time.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(s.syncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalSyncTimeout)
			s.logSyncError(s.Sync(final))
			cancel()
			return
		case <-s.wake:
		case <-ticker.C:
		}
		s.logSyncError(s.Sync(ctx))
	}
}

func (s *Service) logSyncError(err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		s.log.Error("could not save exporter activity", slog.Any("error", err))
	}
}

// Sync records new exporters and saves the collector's counters now. Run
// calls it; it is exported for tests and tools.
func (s *Service) Sync(ctx context.Context) error {
	now := s.now().UTC()
	s.mu.Lock()
	discovered := s.discovered
	s.discovered = map[netip.Addr]struct{}{}
	s.mu.Unlock()

	sightings := s.sightings(discovered, now)
	before := s.table.Load()
	added, err := s.store.Record(ctx, sightings, now)
	// Reload whenever the gate reported unknown exporters, even if none was
	// added: one may already be stored, for example if a device was deleted
	// while this sync was recording it again.
	if err == nil && (added > 0 || len(discovered) > 0) {
		if err = s.Load(ctx); err == nil {
			after := *s.table.Load()
			for _, sg := range sightings {
				if _, known := (*before)[sg.Addr]; !known && after[sg.Addr].status == ingest.ExporterPending {
					s.log.Info("new exporter is waiting for approval", slog.String("exporter", sg.Addr.String()))
				}
			}
		}
	}
	if err != nil {
		// Try the new exporters again next time.
		s.mu.Lock()
		for addr := range discovered {
			if len(s.discovered) < s.maxPending {
				s.discovered[addr] = struct{}{}
			}
		}
		s.mu.Unlock()
		return err
	}
	return nil
}

// sightings builds the sightings for a sync: every exporter the collector is
// tracking, plus the discovered exporters it doesn't report (which happens
// only without a stats source).
func (s *Service) sightings(discovered map[netip.Addr]struct{}, now time.Time) []Sighting {
	snap, _ := s.snapshot()
	out := make([]Sighting, 0, len(snap.Exporters)+len(discovered))
	seen := make(map[netip.Addr]struct{}, len(snap.Exporters))

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range snap.Exporters {
		addr := normalizeAddr(e.Addr)
		if _, dup := seen[addr]; dup {
			continue
		}
		seen[addr] = struct{}{}
		_, isNew := discovered[addr]
		out = append(out, Sighting{
			Addr:       addr,
			New:        isNew,
			Protocol:   protocolName(e),
			FirstSeen:  e.FirstSeen,
			LastSeen:   e.LastSeen,
			PacketRate: e.PacketRate,
			FlowRate:   s.updateFlowRateLocked(addr, e.Records, now),
		})
	}
	for addr := range s.lastSync {
		if _, ok := seen[addr]; !ok {
			// The collector forgot the exporter.
			delete(s.lastSync, addr)
			delete(s.flowRates, addr)
		}
	}
	for addr := range discovered {
		if _, ok := seen[addr]; !ok {
			out = append(out, Sighting{Addr: addr, New: true, FirstSeen: now, LastSeen: now})
		}
	}
	return out
}

// minRateInterval is the shortest interval a flow rate is measured over;
// syncs triggered by new exporters can come closer together.
const minRateInterval = 5 * time.Second

func (s *Service) updateFlowRateLocked(addr netip.Addr, records uint64, now time.Time) float64 {
	last, ok := s.lastSync[addr]
	switch {
	case !ok || records < last.records:
		// First sighting, or the collector restarted its counters: there is
		// no measurement yet.
		s.lastSync[addr] = recordCount{records: records, at: now}
		delete(s.flowRates, addr)
	case now.Sub(last.at) >= minRateInterval:
		s.flowRates[addr] = float64(records-last.records) / now.Sub(last.at).Seconds()
		s.lastSync[addr] = recordCount{records: records, at: now}
	}
	return s.flowRates[addr]
}

func protocolName(e collector.ExporterStats) string {
	if e.Version == 0 {
		return ""
	}
	return e.Version.String()
}

// flowRate returns the latest measured flow rate of the exporter at addr.
func (s *Service) flowRate(addr netip.Addr) (float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rate, ok := s.flowRates[addr]
	return rate, ok
}
