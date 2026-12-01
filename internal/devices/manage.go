package devices

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/collector"
)

// Live holds an exporter's counters from the collector. They count from
// when the collector started tracking the exporter: when the service
// started, or when the exporter resumed sending after being idle for an
// hour.
type Live struct {
	// Since is when the collector started tracking the exporter.
	Since             time.Time
	Packets           uint64
	Bytes             uint64
	Flows             uint64
	DecodeErrors      uint64
	Unsupported       uint64
	TemplateMisses    uint64
	DroppedSets       uint64
	RejectedTemplates uint64
	QueueDrops        uint64
	// LastError describes the latest problem with the exporter's packets,
	// or is empty; LastErrorAt is when it happened. See
	// collector.ExporterStats.
	LastError   string
	LastErrorAt time.Time
}

// View is a device with its latest activity: the stored device, with
// LastSeen and the rates updated from the collector when it is tracking the
// exporter.
type View struct {
	Device
	// Live is nil when the collector is not tracking the exporter, because
	// it has been idle or the service just started.
	Live *Live
}

// List returns every device with its latest activity, ordered by ID.
func (s *Service) List(ctx context.Context) ([]View, error) {
	devices, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	live := s.liveStats()
	views := make([]View, len(devices))
	for i, d := range devices {
		views[i] = s.view(d, live)
	}
	return views, nil
}

// Get returns one device with its latest activity.
func (s *Service) Get(ctx context.Context, id uint32) (View, error) {
	d, err := s.store.Get(ctx, id)
	if err != nil {
		return View{}, err
	}
	return s.view(d, s.liveStats()), nil
}

func (s *Service) liveStats() map[netip.Addr]collector.ExporterStats {
	snap, ok := s.snapshot()
	if !ok {
		return nil
	}
	out := make(map[netip.Addr]collector.ExporterStats, len(snap.Exporters))
	for _, e := range snap.Exporters {
		out[normalizeAddr(e.Addr)] = e
	}
	return out
}

func (s *Service) view(d Device, live map[netip.Addr]collector.ExporterStats) View {
	v := View{Device: d}
	e, ok := live[d.Addr]
	if !ok {
		// A device the collector isn't tracking has been silent for a long
		// time, unless the service just restarted; then its stored rates
		// are still a fair estimate for a little while.
		if s.now().Sub(d.LastSeen) > 2*s.syncInterval {
			v.PacketRate, v.FlowRate = 0, 0
		}
		return v
	}
	if e.LastSeen.After(v.LastSeen) {
		v.LastSeen = e.LastSeen
	}
	if name := protocolName(e); name != "" {
		v.Protocol = name
	}
	v.PacketRate = e.PacketRate
	if rate, ok := s.flowRate(d.Addr); ok {
		v.FlowRate = rate
	}
	v.Live = &Live{
		Since:             e.FirstSeen,
		Packets:           e.Packets,
		Bytes:             e.Bytes,
		Flows:             e.Records,
		DecodeErrors:      e.DecodeErrors,
		Unsupported:       e.Unsupported,
		TemplateMisses:    e.TemplateMisses,
		DroppedSets:       e.DroppedSets,
		RejectedTemplates: e.RejectedTemplates,
		QueueDrops:        e.QueueDrops,
		LastError:         e.LastError,
		LastErrorAt:       e.LastErrorAt,
	}
	return v
}

// Approve approves a device and names it. Its flows are kept from now on.
// A pending or ignored device can be approved.
func (s *Service) Approve(ctx context.Context, id uint32, name string) (View, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return View{}, err
	}
	status := StatusApproved
	return s.update(ctx, id, Update{Name: &name, Status: &status})
}

// Rename changes a device's name.
func (s *Service) Rename(ctx context.Context, id uint32, name string) (View, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return View{}, err
	}
	return s.update(ctx, id, Update{Name: &name})
}

// SetVendorHint records a device's vendor, such as VendorMikroTik, which
// decides which setup helper Eddymeter offers for it. An empty hint clears
// it.
func (s *Service) SetVendorHint(ctx context.Context, id uint32, hint string) (View, error) {
	hint, err := NormalizeVendorHint(hint)
	if err != nil {
		return View{}, err
	}
	return s.update(ctx, id, Update{VendorHint: &hint})
}

// SetDirectionFrom sets how the direction of a device's traffic is
// derived. It applies to reports right away, past flows included, once the
// change reaches ClickHouse.
func (s *Service) SetDirectionFrom(ctx context.Context, id uint32, dir DirectionFrom) (View, error) {
	if !dir.Valid() {
		return View{}, &ValidationError{Message: `direction must come from "interfaces" or "addresses"`}
	}
	return s.update(ctx, id, Update{DirectionFrom: &dir})
}

// Ignore stops collecting flows from a device. It keeps its name, so it can
// be approved again later.
func (s *Service) Ignore(ctx context.Context, id uint32) (View, error) {
	status := StatusIgnored
	return s.update(ctx, id, Update{Status: &status})
}

// Unignore moves an ignored device back to pending, to be approved or
// ignored again. It returns ErrNotIgnored if the device isn't ignored.
func (s *Service) Unignore(ctx context.Context, id uint32) (View, error) {
	pending, ignored := StatusPending, StatusIgnored
	v, err := s.update(ctx, id, Update{Status: &pending, IfStatus: &ignored})
	if errors.Is(err, ErrWrongStatus) {
		return View{}, ErrNotIgnored
	}
	return v, err
}

// Delete removes a device. If the exporter is still sending, it is recorded
// again as a new pending device, with a new ID.
func (s *Service) Delete(ctx context.Context, id uint32) error {
	s.tableMu.Lock()
	defer s.tableMu.Unlock()
	d, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	s.patchTableLocked(d, true)
	return nil
}

func (s *Service) update(ctx context.Context, id uint32, u Update) (View, error) {
	s.tableMu.Lock()
	d, err := s.store.Update(ctx, id, u, s.now().UTC().Truncate(time.Microsecond))
	if err == nil {
		s.patchTableLocked(d, false)
	}
	s.tableMu.Unlock()
	if err != nil {
		return View{}, err
	}
	return s.view(d, s.liveStats()), nil
}
