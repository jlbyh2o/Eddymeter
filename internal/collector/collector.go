// Package collector receives NetFlow v5, NetFlow v9, IPFIX, and sFlow v5
// packets over UDP, decodes them, and passes the flow records to a flow.Sink
// in batches.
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
	"maps"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/decode"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// DefaultListen are the standard NetFlow (2055), IPFIX (4739), and sFlow
// (6343) ports.
var DefaultListen = []string{":2055", ":4739", ":6343"}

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

	// mu guards the fields below. SetListen holds it while it opens and
	// closes sockets.
	mu sync.Mutex
	// listeners are the open sockets, in the order of cfg.Listen; nil until
	// Listen or ListenAvailable is called. After ListenAvailable, or when
	// SetListen could not restore a socket, some addresses in cfg.Listen
	// may have no socket; failures holds why.
	listeners []*listener
	failures  map[string]*ListenError
	started   bool
	stopped   bool
	// workers and readers are set when Run starts, so SetListen can start
	// read loops for new sockets.
	workers []*worker
	readers sync.WaitGroup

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
	listen, err := checkListen(cfg.Listen)
	if err != nil {
		return nil, err
	}
	cfg.Listen = listen
	return &Collector{
		cfg:       cfg,
		sink:      sink,
		log:       logger.With(slog.String("component", "collector")),
		seed:      maphash.MakeSeed(),
		exporters: newExporterTable(cfg.MaxExporters),
	}, nil
}

// listener is an open socket and the configured address it was opened for.
type listener struct {
	addr string
	conn *net.UDPConn
}

// checkListen validates a list of listen addresses and returns a copy.
func checkListen(addrs []string) ([]string, error) {
	if len(addrs) == 0 {
		return nil, errors.New("collector: no listen addresses")
	}
	out := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return nil, fmt.Errorf("collector: listen address %q: %w", addr, err)
		}
		if _, port, _ := net.SplitHostPort(addr); port != "0" && slices.Contains(out, addr) {
			return nil, fmt.Errorf("collector: listen address %q is listed twice", addr)
		}
		out = append(out, addr)
	}
	return out, nil
}

// Listen opens the UDP sockets, so the caller can report a port that is
// already in use before starting. Run calls it if it hasn't been called. If
// Listen succeeds, call Run to serve and eventually close the sockets.
func (c *Collector) Listen() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listeners != nil {
		return errors.New("collector: already listening")
	}
	if c.stopped {
		return errors.New("collector: stopped")
	}
	listeners, err := openAll(c.cfg.Listen, c.cfg.ReadBuffer)
	if err != nil {
		return err
	}
	c.listeners = listeners
	return nil
}

// ListenAvailable opens a socket for every listen address it can and
// returns an error for each one it can't. Unlike Listen, it leaves the
// collector listening on the addresses that worked, even if none did, so
// flow collection can start with a port that another program has taken.
// ListenFailures reports the missing addresses until they are opened, by
// SetListen or RetryFailed, or removed from the configuration.
func (c *Collector) ListenAvailable() []error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listeners != nil {
		return []error{errors.New("collector: already listening")}
	}
	if c.stopped {
		return []error{errors.New("collector: stopped")}
	}
	var errs []error
	c.listeners = []*listener{}
	for _, addr := range c.cfg.Listen {
		conn, err := listen(addr, c.cfg.ReadBuffer)
		if err != nil {
			c.recordFailure(addr, err)
			errs = append(errs, err)
			continue
		}
		c.listeners = append(c.listeners, &listener{addr: addr, conn: conn})
	}
	return errs
}

// recordFailure notes why addr has no socket. It must be called with c.mu
// held.
func (c *Collector) recordFailure(addr string, err error) {
	listenErr, ok := errors.AsType[*ListenError](err)
	if !ok {
		listenErr = &ListenError{Addr: addr, Err: err}
	}
	if c.failures == nil {
		c.failures = map[string]*ListenError{}
	}
	c.failures[addr] = listenErr
}

// ListenFailures returns, for each listen address without a socket, why it
// could not be opened.
func (c *Collector) ListenFailures() []*ListenError {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*ListenError
	for _, addr := range c.cfg.Listen {
		if f := c.failures[addr]; f != nil {
			out = append(out, f)
		}
	}
	return out
}

// openAll opens a socket for each address. If any fails, it closes the
// ones it opened.
func openAll(addrs []string, readBuffer int) ([]*listener, error) {
	out := make([]*listener, 0, len(addrs))
	for _, addr := range addrs {
		conn, err := listen(addr, readBuffer)
		if err != nil {
			closeAll(out)
			return nil, err
		}
		out = append(out, &listener{addr: addr, conn: conn})
	}
	return out, nil
}

func closeAll(listeners []*listener) {
	for _, l := range listeners {
		_ = l.conn.Close()
	}
}

// ListenError reports a UDP address the collector could not listen on.
type ListenError struct {
	Addr string
	Err  error
}

func (e *ListenError) Error() string {
	return fmt.Sprintf("collector: listen on UDP %s: %v", e.Addr, e.Err)
}

func (e *ListenError) Unwrap() error { return e.Err }

// Reason explains the failure in words meant for an admin.
func (e *ListenError) Reason() string {
	_, port, _ := net.SplitHostPort(e.Addr)
	switch {
	case errors.Is(e.Err, syscall.EADDRINUSE):
		return fmt.Sprintf("UDP port %s is already in use by another program.", port)
	case errors.Is(e.Err, syscall.EACCES):
		return fmt.Sprintf("Flowalyzer is not allowed to listen on UDP port %s. Ports below 1024 need extra privileges; use a higher port.", port)
	case errors.Is(e.Err, syscall.EADDRNOTAVAIL):
		return fmt.Sprintf("This server has no address %s.", e.Addr)
	}
	return fmt.Sprintf("Flowalyzer can't listen on UDP %s: %v.", e.Addr, e.Err)
}

func listen(addr string, readBuffer int) (*net.UDPConn, error) {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, &ListenError{Addr: addr, Err: err}
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return nil, &ListenError{Addr: addr, Err: err}
	}
	// Best effort: the system may cap or refuse the size, which only makes
	// drops under bursts more likely.
	_ = conn.SetReadBuffer(readBuffer)
	return conn, nil
}

// SetListen changes the addresses the collector listens on, while it runs.
// Sockets for addresses that stay in the list are kept open, so their
// exporters lose nothing; sockets for removed addresses are closed. Decode
// state, counters, and queued packets are kept.
//
// Addresses without a socket, including those that could not be opened
// before (see ListenFailures), are opened again. An address that could not
// be opened before and still can't is not an error: it stays in the
// configuration, and ListenFailures keeps reporting it, so a port another
// program holds doesn't block other changes.
//
// If a newly added address can't be opened, for example because its port
// is in use, SetListen returns the error and keeps listening on the old
// addresses. A new address that conflicts with a removed one, such as
// ":2055" replacing "0.0.0.0:2055", is opened after the removed socket is
// closed; if it still fails, the removed socket is opened again.
//
// Before Listen is called, SetListen only changes the configuration.
func (c *Collector) SetListen(addrs []string) error {
	return c.setListen(addrs, false)
}

// RestoreListen is SetListen for undoing a change that was rejected after
// it was applied, such as one whose settings could not be saved. An address
// that can't be opened is never an error: it stays in the configuration and
// ListenFailures reports it, so the collector matches the settings that are
// kept even when a port that was failing before the change still fails. It
// returns an error only for an invalid address or a stopped collector.
func (c *Collector) RestoreListen(addrs []string) error {
	return c.setListen(addrs, true)
}

// setListen implements SetListen and RestoreListen. With tolerate, an
// address that can't be opened is recorded as a failure, not returned.
func (c *Collector) setListen(addrs []string, tolerate bool) error {
	addrs, err := checkListen(addrs)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return errors.New("collector: stopped")
	}
	if c.listeners == nil {
		c.cfg.Listen = addrs
		return nil
	}
	return c.setListenLocked(addrs, tolerate)
}

// RetryFailed tries again to open the listen addresses that could not be
// opened (see ListenFailures), and returns those that still can't. It
// doesn't change the configuration.
func (c *Collector) RetryFailed() []*ListenError {
	c.mu.Lock()
	if len(c.failures) > 0 && c.listeners != nil && !c.stopped {
		if err := c.setListenLocked(c.cfg.Listen, false); err != nil {
			// Not reached: every address without a socket failed before.
			c.log.Error("could not retry the flow ports", slog.Any("error", err))
		}
	}
	c.mu.Unlock()
	return c.ListenFailures()
}

// setListenLocked implements setListen once Listen has been called. It must
// be called with c.mu held.
func (c *Collector) setListenLocked(addrs []string, tolerate bool) error {
	// Match each address with an open socket for it, if there is one.
	// Addresses can repeat only with port 0, which picks a new port each
	// time.
	pool := make(map[string][]*listener, len(c.listeners))
	for _, l := range c.listeners {
		pool[l.addr] = append(pool[l.addr], l)
	}
	kept := make([]*listener, len(addrs))
	var added []indexedAddr
	for i, addr := range addrs {
		if open := pool[addr]; len(open) > 0 {
			kept[i], pool[addr] = open[0], open[1:]
			continue
		}
		added = append(added, indexedAddr{index: i, addr: addr})
	}
	var removed []*listener
	for _, l := range c.listeners {
		if slices.Contains(pool[l.addr], l) {
			removed = append(removed, l)
		}
	}

	opened, failed, err := c.openAdded(added, tolerate)
	removedClosed := false
	if len(removed) > 0 && (errors.Is(err, syscall.EADDRINUSE) || anyInUse(failed)) {
		// A new address may conflict with one being removed. Close the
		// removed sockets and try again.
		closeAll(slices.Collect(maps.Values(opened)))
		closeAll(removed)
		removedClosed = true
		opened, failed, err = c.openAdded(added, tolerate)
		if err != nil {
			c.reopen(removed)
		}
	}
	if err != nil {
		return err
	}
	if !removedClosed {
		closeAll(removed)
	}

	next := make([]*listener, 0, len(addrs))
	for i, l := range kept {
		if l == nil {
			if l = opened[i]; l == nil {
				continue // Still failing; recorded in failed.
			}
			c.startReader(l.conn)
		}
		next = append(next, l)
	}
	changed := !slices.Equal(c.cfg.Listen, addrs) || len(removed) > 0 || len(opened) > 0
	c.listeners = next
	c.cfg.Listen = addrs
	c.failures = failed
	if changed {
		c.log.Info("collector listen addresses changed", slog.Any("udp", c.listenAddrsLocked()))
	}
	for _, f := range failed {
		c.log.Debug("still can't open a flow port", slog.Any("error", f))
	}
	return nil
}

// openAdded opens a socket for each address that SetListen adds, keyed by
// its index in added. An address that could not be opened before and still
// can't, or any address with tolerate, is returned in failed rather than as
// an error. Any other failure closes the sockets opened so far and is
// returned. It must be called with c.mu held.
func (c *Collector) openAdded(added []indexedAddr, tolerate bool) (opened map[int]*listener, failed map[string]*ListenError, err error) {
	opened = make(map[int]*listener, len(added))
	for _, a := range added {
		conn, err := listen(a.addr, c.cfg.ReadBuffer)
		if err != nil {
			if tolerate || c.failures[a.addr] != nil {
				if failed == nil {
					failed = map[string]*ListenError{}
				}
				listenErr, _ := errors.AsType[*ListenError](err)
				failed[a.addr] = listenErr
				continue
			}
			closeAll(slices.Collect(maps.Values(opened)))
			return nil, nil, err
		}
		opened[a.index] = &listener{addr: a.addr, conn: conn}
	}
	return opened, failed, nil
}

// indexedAddr is a listen address and its position in the configuration.
type indexedAddr struct {
	index int
	addr  string
}

// anyInUse reports whether any failure is a port in use.
func anyInUse(failed map[string]*ListenError) bool {
	for _, f := range failed {
		if errors.Is(f, syscall.EADDRINUSE) {
			return true
		}
	}
	return false
}

// reopen opens the sockets of listeners that SetListen closed, after it
// failed to replace them. It must be called with c.mu held. Their read loops
// have ended, so new ones are started.
func (c *Collector) reopen(closed []*listener) {
	for _, l := range closed {
		// Use the port the socket had, in case it was configured as 0.
		conn, err := listen(l.conn.LocalAddr().String(), c.cfg.ReadBuffer)
		if err != nil {
			// Another process took the port in the moment it was free.
			c.log.Error("could not listen again on a flow port after a failed change",
				slog.String("listen", l.addr), slog.Any("error", err))
			c.listeners = slices.DeleteFunc(c.listeners, func(x *listener) bool { return x == l })
			c.recordFailure(l.addr, err)
			continue
		}
		l.conn = conn
		c.startReader(conn)
	}
}

// startReader starts the read loop of a socket if Run has started. It must
// be called with c.mu held.
func (c *Collector) startReader(conn *net.UDPConn) {
	if !c.started || c.stopped {
		return
	}
	workers := c.workers
	c.readers.Go(func() { c.read(conn, workers) })
}

// listenAddrsLocked returns the local addresses of the open sockets. It
// must be called with c.mu held.
func (c *Collector) listenAddrsLocked() []string {
	out := make([]string, len(c.listeners))
	for i, l := range c.listeners {
		out[i] = l.conn.LocalAddr().String()
	}
	return out
}

// Addrs returns the addresses the collector is listening on, after Listen.
// It is useful when listening on port 0.
func (c *Collector) Addrs() []netip.AddrPort {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]netip.AddrPort, 0, len(c.listeners))
	for _, l := range c.listeners {
		if a, ok := l.conn.LocalAddr().(*net.UDPAddr); ok {
			out = append(out, a.AddrPort())
		}
	}
	return out
}

// ListenConfig returns the configured listen addresses, such as ":2055".
func (c *Collector) ListenConfig() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.cfg.Listen)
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
	listening := c.listeners != nil
	c.mu.Unlock()
	if !listening {
		// If this fails, Run can be called again.
		if err := c.Listen(); err != nil {
			return err
		}
	}

	workers := make([]*worker, c.cfg.Workers)
	var workerWG sync.WaitGroup
	for i := range workers {
		workers[i] = newWorker(c, i)
		workerWG.Go(workers[i].run)
	}

	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		for _, w := range workers {
			close(w.queue)
		}
		workerWG.Wait()
		return errors.New("collector: Run called twice")
	}
	c.started = true
	c.workers = workers
	for _, l := range c.listeners {
		c.startReader(l.conn)
	}
	addrs := c.listenAddrsLocked()
	c.mu.Unlock()
	c.log.Info("collector listening", slog.Any("udp", addrs), slog.Int("workers", c.cfg.Workers))

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var bookkeepingWG sync.WaitGroup
	bookkeepingWG.Go(func() { c.bookkeeping(runCtx) })

	<-runCtx.Done()
	// Once stopped is set, SetListen starts no more read loops, so waiting
	// for the readers is safe.
	c.mu.Lock()
	c.stopped = true
	closeAll(c.listeners)
	c.mu.Unlock()
	c.readers.Wait()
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
		e.noteError(now, constMessage(msgQueueDrops))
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
