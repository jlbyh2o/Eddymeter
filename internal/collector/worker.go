package collector

import (
	"errors"
	"log/slog"
	"net/netip"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/decode"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// Messages of ExporterStats.LastError.
const (
	msgRejectedTemplates = "ignored templates: too many templates, or invalid template IDs"
	msgDroppedSets       = "dropped data sets whose template didn't arrive in time or didn't match them"
	msgQueueDrops        = "dropped packets because decoding fell behind"
)

// packet is a datagram queued for decoding.
type packet struct {
	data     []byte
	received time.Time
	exporter *exporter
}

// session is a worker's decoding state for one exporter.
type session struct {
	*decode.Session
	lastSeen   time.Time
	lastErrLog time.Time
}

// worker decodes the packets of the exporters assigned to it and passes the
// records to the sink in batches. Only its own goroutine touches its state.
type worker struct {
	c        *Collector
	id       int
	queue    chan packet
	sessions map[netip.Addr]*session
	batch    []flow.Record
}

func newWorker(c *Collector, id int) *worker {
	return &worker{
		c:        c,
		id:       id,
		queue:    make(chan packet, c.cfg.QueueLen),
		sessions: make(map[netip.Addr]*session),
	}
}

// run decodes queued packets until the queue is closed, flushing records at
// least every FlushInterval, then flushes what's left.
func (w *worker) run() {
	ticker := time.NewTicker(w.c.cfg.FlushInterval)
	defer ticker.Stop()
	lastHousekeeping := time.Now()
	for {
		select {
		case p, ok := <-w.queue:
			if !ok {
				w.flush()
				return
			}
			w.handle(p)
			if len(w.batch) >= w.c.cfg.BatchSize {
				w.flush()
			}
		case now := <-ticker.C:
			w.flush()
			if now.Sub(lastHousekeeping) >= housekeepingInterval {
				w.housekeeping(now)
				lastHousekeeping = now
			}
		}
	}
}

// handle decodes one packet and updates its exporter's counters.
func (w *worker) handle(p packet) {
	addr := p.exporter.addr
	s := w.sessions[addr]
	if s == nil {
		s = &session{Session: decode.NewSession(addr, w.c.cfg.Limits)}
		w.sessions[addr] = s
	}
	s.lastSeen = p.received

	if w.batch == nil {
		w.batch = make([]flow.Record, 0, w.c.cfg.BatchSize)
	}
	var (
		res decode.Result
		err error
	)
	w.batch, res, err = s.Decode(w.batch, p.data, p.received)

	e := p.exporter
	if res.Version != decode.VersionUnknown {
		e.version.Store(uint32(res.Version))
	}
	e.records.Add(count(res.Records))
	e.templateMisses.Add(count(res.TemplateMisses))
	e.droppedSets.Add(count(res.DroppedSets))
	e.rejected.Add(count(res.RejectedTemplates))
	switch {
	case err != nil:
		if errors.Is(err, decode.ErrUnsupported) {
			e.unsupported.Add(1)
			e.noteError(p.received, err.Error)
		} else {
			e.decodeErrors.Add(1)
			e.noteError(p.received, func() string { return "can't decode a packet: " + err.Error() })
		}
	case res.RejectedTemplates > 0:
		e.noteError(p.received, constMessage(msgRejectedTemplates))
	case res.DroppedSets > 0:
		e.noteError(p.received, constMessage(msgDroppedSets))
	}

	if (err == nil && res.RejectedTemplates == 0) || p.received.Sub(s.lastErrLog) < errorLogInterval {
		return
	}
	s.lastErrLog = p.received
	if err != nil {
		w.c.log.Warn("can't decode flow export packet",
			slog.String("exporter", addr.String()),
			slog.String("error", err.Error()))
	} else {
		w.c.log.Warn("ignoring flow templates: too many templates or invalid template IDs",
			slog.String("exporter", addr.String()),
			slog.Int("templates", s.Templates()))
	}
}

// flush passes the batched records to the sink.
func (w *worker) flush() {
	if len(w.batch) == 0 {
		return
	}
	batch := w.batch
	w.batch = nil
	w.c.sink.Push(batch)
}

// housekeeping drops expired pending data sets and forgets exporters that
// have been idle longer than IdleTimeout.
func (w *worker) housekeeping(now time.Time) {
	for addr, s := range w.sessions {
		var dropped int
		if now.Sub(s.lastSeen) > w.c.cfg.IdleTimeout {
			dropped = s.Pending()
			delete(w.sessions, addr)
		} else {
			dropped = s.Expire(now)
		}
		if dropped > 0 {
			if e := w.c.exporters.lookup(addr); e != nil {
				e.droppedSets.Add(count(dropped))
				e.noteError(now, constMessage(msgDroppedSets))
			}
		}
	}
}

// count converts a non-negative count for an atomic counter.
func count(n int) uint64 {
	if n < 0 {
		return 0
	}
	return uint64(n)
}
