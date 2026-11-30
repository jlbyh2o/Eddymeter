package interfaces

import (
	"net/netip"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// observation is the traffic of one batch on one interface.
type observation struct {
	key         Key
	stats       Stats
	first, last time.Time
}

// Observe counts the traffic in records on each interface, to be saved by
// the next sync. It is meant to sit in the ingest path after the device
// gate and the enricher: records need their DeviceID, and their byte counts
// scaled by the sampling rate. Records without a DeviceID are skipped, and
// ifIndex 0 (the device itself) is not counted.
//
// Observe only reads records and does not keep them. It does no I/O and
// takes one short lock per call, so it is cheap enough to call for every
// batch. It is safe for concurrent use.
func (s *Service) Observe(records []flow.Record) {
	// A batch normally comes from one device and touches a few interfaces,
	// so a short list searched linearly beats a map.
	var buf [16]observation
	batch := buf[:0]
	now := time.Time{}
	for i := range records {
		r := &records[i]
		if r.DeviceID == 0 {
			continue
		}
		t := r.TimeReceived
		if t.IsZero() {
			if now.IsZero() {
				now = s.now().UTC()
			}
			t = now
		}
		if r.InIf != 0 {
			// Arriving on the interface: the far side is the source.
			batch = observe(batch, Key{r.DeviceID, r.InIf}, r.SrcAddr, r.Bytes, t)
		}
		if r.OutIf != 0 {
			// Leaving through it: the far side is the destination after NAT,
			// which for inbound traffic is the internal host.
			dst := r.NATDstAddr
			if !dst.IsValid() {
				dst = r.DstAddr
			}
			batch = observe(batch, Key{r.DeviceID, r.OutIf}, dst, r.Bytes, t)
		}
	}
	if len(batch) == 0 {
		return
	}

	s.pendMu.Lock()
	defer s.pendMu.Unlock()
	for _, o := range batch {
		s.mergeLocked(o.key, o.stats, o.first, o.last)
	}
}

func observe(batch []observation, key Key, far netip.Addr, bytes uint64, t time.Time) []observation {
	i := len(batch) - 1
	for ; i >= 0; i-- {
		if batch[i].key == key {
			break
		}
	}
	if i < 0 {
		batch = append(batch, observation{key: key, first: t, last: t})
		i = len(batch) - 1
	}
	o := &batch[i]
	o.stats.Flows++
	o.stats.Bytes += bytes
	switch classify(far) {
	case classPublic:
		o.stats.PublicBytes += bytes
		o.stats.ClassifiedFlows++
	case classPrivate:
		o.stats.PrivateBytes += bytes
		o.stats.ClassifiedFlows++
	}
	if t.Before(o.first) {
		o.first = t
	}
	if t.After(o.last) {
		o.last = t
	}
	return batch
}

// mergeLocked adds traffic to the pending activity. Traffic on new
// interfaces is dropped and counted when maxPending interfaces are already
// waiting. s.pendMu must be held.
func (s *Service) mergeLocked(key Key, stats Stats, first, last time.Time) {
	a, ok := s.pending[key]
	if !ok {
		if len(s.pending) >= s.maxPending {
			s.dropped += stats.Flows
			return
		}
		s.pending[key] = &Activity{Key: key, Stats: stats, FirstSeen: first, LastSeen: last}
		return
	}
	a.Stats.add(stats)
	if first.Before(a.FirstSeen) {
		a.FirstSeen = first
	}
	if last.After(a.LastSeen) {
		a.LastSeen = last
	}
}
