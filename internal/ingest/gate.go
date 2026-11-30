package ingest

import (
	"net/netip"
	"sync/atomic"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// ExporterStatus is what the device gate does with an exporter's flows.
type ExporterStatus uint8

// Exporter statuses.
const (
	// ExporterUnknown is an exporter that has not been recorded yet.
	ExporterUnknown ExporterStatus = iota
	// ExporterPending is waiting for an admin to approve or ignore it.
	ExporterPending
	// ExporterApproved is an approved device; its flows are kept.
	ExporterApproved
	// ExporterIgnored is a device an admin chose to ignore.
	ExporterIgnored
)

// DeviceTable tells the device gate which exporters are approved.
// *devices.Service implements it.
//
// Both methods are called for every batch of records, so they must be fast
// and must not block: no database round trips.
type DeviceTable interface {
	// LookupExporter returns the status of the exporter at addr and, for an
	// approved device, its device ID (greater than 0).
	LookupExporter(addr netip.Addr) (id uint32, status ExporterStatus)
	// ExporterDiscovered reports flows from an unknown exporter, so it can
	// be recorded as pending. It may be called repeatedly for the same
	// address until the exporter is known.
	ExporterDiscovered(addr netip.Addr)
}

// GateStats are a Gate's counters since it was created.
type GateStats struct {
	// Passed counts records from approved devices.
	Passed uint64
	// Pending, Ignored, and Unknown count records discarded because their
	// exporter had that status.
	Pending uint64
	Ignored uint64
	Unknown uint64
}

// Gate is the device gate: a flow.Sink that keeps records from approved
// devices, sets their DeviceID, and passes them to the next sink. Records
// from pending, ignored, and unknown exporters are discarded and counted, and
// unknown exporters are reported to the device table.
//
// A Gate is safe for concurrent use.
type Gate struct {
	devices DeviceTable
	next    flow.Sink

	passed  atomic.Uint64
	pending atomic.Uint64
	ignored atomic.Uint64
	unknown atomic.Uint64
}

// NewGate returns a Gate that checks exporters in devices and passes the
// records it keeps to next.
func NewGate(devices DeviceTable, next flow.Sink) *Gate {
	return &Gate{devices: devices, next: next}
}

var _ flow.Sink = (*Gate)(nil)

// Push implements flow.Sink. It filters records in place and passes the
// records it keeps to the next sink, if there are any.
func (g *Gate) Push(records []flow.Record) {
	var passed, pending, ignored, unknown uint64

	// Batches usually come from a single exporter, so remember the last
	// lookup instead of repeating it for every record.
	var (
		lastAddr   netip.Addr
		lastID     uint32
		lastStatus ExporterStatus
		looked     bool
	)
	kept := records[:0]
	for i := range records {
		addr := records[i].ExporterAddr
		if !looked || addr != lastAddr {
			lastAddr, looked = addr, true
			lastID, lastStatus = g.devices.LookupExporter(addr)
			if lastStatus == ExporterUnknown && addr.IsValid() {
				g.devices.ExporterDiscovered(addr)
			}
		}
		switch lastStatus {
		case ExporterApproved:
			records[i].DeviceID = lastID
			kept = append(kept, records[i])
			passed++
		case ExporterPending:
			pending++
		case ExporterIgnored:
			ignored++
		default:
			unknown++
		}
	}

	g.passed.Add(passed)
	g.pending.Add(pending)
	g.ignored.Add(ignored)
	g.unknown.Add(unknown)
	if len(kept) > 0 {
		g.next.Push(kept)
	}
}

// Stats returns the gate's counters.
func (g *Gate) Stats() GateStats {
	return GateStats{
		Passed:  g.passed.Load(),
		Pending: g.pending.Load(),
		Ignored: g.ignored.Load(),
		Unknown: g.unknown.Load(),
	}
}
