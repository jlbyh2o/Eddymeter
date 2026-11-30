// Package collector receives NetFlow v5, NetFlow v9, and IPFIX packets over
// UDP, decodes them, and passes the flow records to a flow.Sink in batches.
//
// Each listening socket accepts every supported protocol; the version is
// detected per packet. Packets are handed from the socket read loops to a
// fixed set of decode workers through bounded queues, so a slow consumer
// causes counted drops rather than unbounded memory use or a stalled socket.
// All packets from one exporter go to the same worker, in order, which keeps
// that exporter's templates consistent.
package collector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"log/slog"
	"net"
	"net/netip"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/decode"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// DefaultListen are the standard NetFlow (2055) and IPFIX (4739) ports.
var DefaultListen = []string{":2055", ":4739"}

// Config configures a Collector. Zero fields take the defaults described.
type Config struct {
	// Listen lists the UDP addresses to listen on, such as ":2055" or
	// "127.0.0.1:4739". The default is DefaultListen.
	Listen []string
	// Workers is the number of decode goroutines. The default is the number
	// of CPUs, up to 4.
	Workers int
	// QueueLen is the number of packets each worker can have waiting. When a
	// worker's queue is full, new packets for it are dropped and counted.
	// The default is 1024.
	QueueLen int
	// BatchSize is the number of records that triggers a Push to the sink.
	// A batch can exceed it by the records of one packet. The default is
	// 1000.
	BatchSize int
	// FlushInterval is the longest a decoded record waits before it is
	// passed to the sink. The default is 500 milliseconds.
	FlushInterval time.Duration
	// ReadBuffer is the socket receive buffer size in bytes, to absorb
	// bursts. The operating system may cap it (on Linux, at
	// net.core.rmem_max). The default is 4 MiB.
	ReadBuffer int
	// MaxExporters is the most exporters tracked at once. Packets from
	// further exporters are dropped and counted. The default is 1024.
	MaxExporters int
	// IdleTimeout is how long an exporter can be silent before its counters
	// and templates are forgotten. The default is one hour.
	IdleTimeout time.Duration
	// Limits bound each exporter's decoding state. Zero fields take their
	// value from decode.DefaultLimits.
	Limits decode.Limits
}

func (c *Config) setDefaults() {
	if len(c.Listen) == 0 {
		c.Listen = DefaultListen
	}
	if c.Workers <= 0 {
		c.Workers = min(runtime.GOMAXPROCS(0), 4)
	}
	if c.QueueLen <= 0 {
		c.QueueLen = 1024
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 1000
	}
	if c.FlushInterval <= 0 {
		c.FlushInterval = 500 * time.Millisecond
	}
	if c.ReadBuffer <= 0 {
		c.ReadBuffer = 4 << 20
	}
	if c.MaxExporters <= 0 {
		c.MaxExporters = 1024
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = time.Hour
	}
}

// Intervals of the background bookkeeping. Variables so tests can shorten
// them.
var (
	rateInterval         = 5 * time.Second
	housekeepingInterval = 30 * time.Second
	// errorLogInterval limits decode error logging per exporter.
	errorLogInterval = time.Minute
)

// maxDatagram is the largest UDP payload.
const maxDatagram = 65535

// Collector receives flow export packets and passes decoded records to a
// flow.Sink.
type Collector struct {
	cfg       Config
	sink      flow.Sink
	log       *slog.Logger
	seed      maphash.Seed
	exporters *exporterTable

	mu      sync.Mutex
	conns   []*net.UDPConn
	started bool

	overLimit  atomic.Uint64
	queueDrops atomic.Uint64
	lastLimit  atomic.Int64 // when the exporter limit was last logged
}

// New returns a Collector that passes decoded records to sink. It doesn't
// open any sockets until Listen or Run is called.
func New(cfg Config, sink flow.Sink, logger *slog.Logger) (*Collector, error) {
	if sink == nil {
		return nil, errors.New("collector: sink is nil")
	}
	if logger == nil {
		logger = slog.Default()
	}
	cfg.setDefaults()
	cfg.Listen = append([]string(nil), cfg.Listen...)
	for _, addr := range cfg.Listen {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return nil, fmt.Errorf("collector: listen address %q: %w", addr, err)
		}
	}
	return &Collector{
		cfg:       cfg,
		sink:      sink,
		log:       logger.With(slog.String("component", "collector")),
		seed:      maphash.MakeSeed(),
		exporters: newExporterTable(cfg.MaxExporters),
	}, nil
}

// Listen opens the UDP sockets, so the caller can report a port that is
// already in use before starting. Run calls it if it hasn't been called. If
// Listen succeeds, call Run to serve and eventually close the sockets.
func (c *Collector) Listen() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conns != nil {
		return errors.New("collector: already listening")
	}
	conns := make([]*net.UDPConn, 0, len(c.cfg.Listen))
	for _, addr := range c.cfg.Listen {
		conn, err := listen(addr, c.cfg.ReadBuffer)
		if err != nil {
			for _, open := range conns {
				_ = open.Close()
			}
			return err
		}
		conns = append(conns, conn)
	}
	c.conns = conns
	return nil
}

func listen(addr string, readBuffer int) (*net.UDPConn, error) {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("collector: listen address %q: %w", addr, err)
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return nil, fmt.Errorf("collector: %w", err)
	}
	// Best effort: the system may cap or refuse the size, which only makes
	// drops under bursts more likely.
	_ = conn.SetReadBuffer(readBuffer)
	return conn, nil
}

// Addrs returns the addresses the collector is listening on, after Listen.
// It is useful when listening on port 0.
func (c *Collector) Addrs() []netip.AddrPort {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]netip.AddrPort, 0, len(c.conns))
	for _, conn := range c.conns {
		if a, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			out = append(out, a.AddrPort())
		}
	}
	return out
}

// Snapshot returns the collector's counters. It is safe to call at any time,
// concurrently with Run.
func (c *Collector) Snapshot() Snapshot {
	return Snapshot{
		Exporters:        c.exporters.snapshot(),
		OverLimitPackets: c.overLimit.Load(),
		QueueDrops:       c.queueDrops.Load(),
	}
}

// Run receives and decodes packets until ctx is canceled, then closes the
// sockets, decodes the packets already queued, passes the remaining records
// to the sink, and returns nil. It returns an error if the sockets can't be
// opened, in which case it can be called again. Once it has started, Run
// can't be called again.
func (c *Collector) Run(ctx context.Context) error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return errors.New("collector: Run called twice")
	}
	listening := c.conns != nil
	c.mu.Unlock()
	if !listening {
		// If this fails, Run can be called again.
		if err := c.Listen(); err != nil {
			return err
		}
	}

	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return errors.New("collector: Run called twice")
	}
	c.started = true
	conns := c.conns
	c.mu.Unlock()
	addrs := make([]string, len(conns))
	for i, conn := range conns {
		addrs[i] = conn.LocalAddr().String()
	}
	c.log.Info("collector listening", slog.Any("udp", addrs), slog.Int("workers", c.cfg.Workers))

	workers := make([]*worker, c.cfg.Workers)
	var workerWG sync.WaitGroup
	for i := range workers {
		workers[i] = newWorker(c, i)
		workerWG.Go(workers[i].run)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var readerWG sync.WaitGroup
	for _, conn := range conns {
		readerWG.Go(func() { c.read(conn, workers) })
	}

	var bookkeepingWG sync.WaitGroup
	bookkeepingWG.Go(func() { c.bookkeeping(runCtx) })

	<-runCtx.Done()
	for _, conn := range conns {
		_ = conn.Close()
	}
	readerWG.Wait()
	bookkeepingWG.Wait()
	for _, w := range workers {
		close(w.queue)
	}
	workerWG.Wait()

	c.log.Info("collector stopped")
	return nil
}

// readErrorBackoff is the pause after a failed socket read, so a persistent
// error doesn't spin a CPU.
const readErrorBackoff = 100 * time.Millisecond

// read receives datagrams from conn and queues them for the workers until
// the socket is closed. Other read errors are logged and retried: a UDP
// socket can report transient errors that don't affect later reads.
func (c *Collector) read(conn *net.UDPConn, workers []*worker) {
	buf := make([]byte, maxDatagram)
	var lastLog time.Time
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if time.Since(lastLog) >= errorLogInterval {
				lastLog = time.Now()
				c.log.Warn("can't read from UDP socket",
					slog.String("listen", conn.LocalAddr().String()),
					slog.String("error", err.Error()))
			}
			time.Sleep(readErrorBackoff)
			continue
		}
		c.dispatch(buf[:n], from.Addr().Unmap(), time.Now().UTC(), workers)
	}
}

// dispatch counts a datagram and queues a copy for the exporter's worker.
func (c *Collector) dispatch(data []byte, addr netip.Addr, now time.Time, workers []*worker) {
	e := c.exporters.get(addr, now)
	if e == nil {
		c.overLimit.Add(1)
		c.logLimit(addr, now)
		return
	}
	e.packets.Add(1)
	e.bytes.Add(uint64(len(data)))

	w := workers[maphash.Comparable(c.seed, addr)%uint64(len(workers))]
	select {
	case w.queue <- packet{data: bytes.Clone(data), received: now, exporter: e}:
	default:
		e.queueDrops.Add(1)
		c.queueDrops.Add(1)
	}
}

func (c *Collector) logLimit(addr netip.Addr, now time.Time) {
	last := c.lastLimit.Load()
	if now.UnixNano()-last < int64(errorLogInterval) || !c.lastLimit.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	c.log.Warn("too many exporters; dropping packets from new ones",
		slog.String("exporter", addr.String()),
		slog.Int("max_exporters", c.cfg.MaxExporters))
}

// bookkeeping updates packet rates and forgets idle exporters until ctx is
// canceled.
func (c *Collector) bookkeeping(ctx context.Context) {
	ticker := time.NewTicker(rateInterval)
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			c.exporters.updateRates(now.Sub(last))
			last = now
			c.exporters.prune(now.Add(-c.cfg.IdleTimeout))
		}
	}
}
