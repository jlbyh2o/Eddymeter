// Package ingest moves decoded flow records toward storage.
package ingest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// Inserter stores one batch of flow records.
//
// token identifies the batch: the Writer passes the same token when it
// retries a batch, so an Inserter can avoid storing a batch twice when an
// attempt that reported an error actually succeeded.
type Inserter interface {
	InsertFlows(ctx context.Context, token string, records []flow.Record) error
}

// Default WriterConfig values.
const (
	DefaultFlushInterval   = time.Second
	DefaultBatchSize       = 50_000
	DefaultMaxPending      = 200_000
	DefaultMaxBlock        = 100 * time.Millisecond
	DefaultInsertTimeout   = 30 * time.Second
	DefaultMaxAttempts     = 10
	DefaultRetryDelay      = 500 * time.Millisecond
	DefaultMaxRetryDelay   = 30 * time.Second
	DefaultShutdownTimeout = 10 * time.Second
)

// WriterConfig tunes a Writer. Zero fields take the matching Default value.
type WriterConfig struct {
	// FlushInterval is the longest a record waits before its batch is
	// inserted.
	FlushInterval time.Duration
	// BatchSize is the most records inserted at once; a full batch is
	// inserted right away.
	BatchSize int
	// MaxPending bounds the records held in memory: buffered, waiting to be
	// inserted, or being retried. At about 300 bytes per record, the default
	// is about 60 MB.
	MaxPending int
	// MaxBlock is how long Push waits for room before dropping records when
	// MaxPending is reached. Once Push has had to drop, it drops without
	// waiting until an insert succeeds, so a database outage doesn't slow
	// the collector down.
	MaxBlock time.Duration
	// InsertTimeout bounds each insert attempt.
	InsertTimeout time.Duration
	// MaxAttempts is how many times a batch is tried before it is dropped.
	MaxAttempts int
	// RetryDelay is the wait before the first retry; it doubles after each
	// failed attempt, up to MaxRetryDelay.
	RetryDelay    time.Duration
	MaxRetryDelay time.Duration
	// ShutdownTimeout bounds the final flush when the writer stops.
	ShutdownTimeout time.Duration
}

func (c WriterConfig) withDefaults() WriterConfig {
	def := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	defInt := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&c.FlushInterval, DefaultFlushInterval)
	defInt(&c.BatchSize, DefaultBatchSize)
	defInt(&c.MaxPending, DefaultMaxPending)
	def(&c.MaxBlock, DefaultMaxBlock)
	def(&c.InsertTimeout, DefaultInsertTimeout)
	defInt(&c.MaxAttempts, DefaultMaxAttempts)
	def(&c.RetryDelay, DefaultRetryDelay)
	def(&c.MaxRetryDelay, DefaultMaxRetryDelay)
	def(&c.ShutdownTimeout, DefaultShutdownTimeout)
	c.MaxPending = max(c.MaxPending, c.BatchSize)
	return c
}

// WriterStats are a Writer's counters since it was created.
type WriterStats struct {
	// Written is the number of records inserted.
	Written uint64
	// Dropped is the number of records discarded: because too many were
	// pending, because their batch failed MaxAttempts times, or because the
	// writer had stopped.
	Dropped uint64
	// FailedInserts is the number of insert attempts that returned an error.
	FailedInserts uint64
	// Pending is the number of records currently held in memory.
	Pending int
	// LastError is the most recent insert error, and LastErrorTime when it
	// happened. LastError is empty if no insert has failed.
	LastError     string
	LastErrorTime time.Time
}

// batch is a group of records inserted together.
type batch struct {
	token   string
	records []flow.Record
}

// Writer batches flow records and hands them to an Inserter. It implements
// flow.Sink.
//
// Records are inserted every FlushInterval or every BatchSize records,
// whichever comes first, one batch at a time. Memory use is bounded by
// MaxPending: when the database falls behind, Push briefly waits for room
// and then drops records, counting them, rather than buffering without
// limit. Failed inserts are retried with exponential backoff.
//
// Call Run to start inserting. Push may be called from any goroutine.
type Writer struct {
	ins    Inserter
	cfg    WriterConfig
	logger *slog.Logger

	mu        sync.Mutex
	current   []flow.Record // filling batch
	ready     []batch       // full batches waiting to be inserted
	pending   int           // records in current, ready, and in flight
	stopped   bool          // Run has returned; Push drops everything
	saturated bool          // Push has dropped since the last successful insert
	room      chan struct{} // closed when pending decreases

	wake chan struct{} // signals Run that a full batch is ready

	written       atomic.Uint64
	dropped       atomic.Uint64
	failedInserts atomic.Uint64

	errMu     sync.Mutex
	lastErr   string
	lastErrAt time.Time
}

var _ flow.Sink = (*Writer)(nil)

// NewWriter returns a Writer that inserts through ins.
func NewWriter(ins Inserter, cfg WriterConfig, logger *slog.Logger) *Writer {
	return &Writer{
		ins:    ins,
		cfg:    cfg.withDefaults(),
		logger: logger,
		room:   make(chan struct{}),
		wake:   make(chan struct{}, 1),
	}
}

// Push queues records for insertion. It copies them into the current batch
// and never keeps the slice itself.
//
// If MaxPending records are already pending, Push waits up to MaxBlock for
// room and then drops what doesn't fit.
func (w *Writer) Push(records []flow.Record) {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	w.mu.Lock()
	for len(records) > 0 {
		if w.stopped {
			break
		}
		n := min(w.cfg.MaxPending-w.pending, len(records))
		if n > 0 {
			w.addLocked(records[:n])
			records = records[n:]
			continue
		}
		if w.saturated {
			break
		}
		if timer == nil {
			timer = time.NewTimer(w.cfg.MaxBlock)
		}
		room := w.room
		w.mu.Unlock()
		select {
		case <-room:
			w.mu.Lock()
		case <-timer.C:
			w.mu.Lock()
			if !w.saturated && !w.stopped {
				w.saturated = true
				w.logger.Warn("flow storage is falling behind; dropping flow records",
					slog.Int("pending", w.pending))
			}
		}
	}
	w.mu.Unlock()

	if len(records) > 0 {
		w.dropped.Add(uint64(len(records)))
	}
}

// addLocked appends records to the current batch, moving full batches to
// the ready queue. w.mu must be held.
func (w *Writer) addLocked(records []flow.Record) {
	w.pending += len(records)
	for len(records) > 0 {
		if w.current == nil {
			w.current = make([]flow.Record, 0, min(w.cfg.BatchSize, max(len(records), 1024)))
		}
		n := min(w.cfg.BatchSize-len(w.current), len(records))
		w.current = append(w.current, records[:n]...)
		records = records[n:]
		if len(w.current) == w.cfg.BatchSize {
			w.ready = append(w.ready, batch{token: newToken(), records: w.current})
			w.current = nil
			select {
			case w.wake <- struct{}{}:
			default:
			}
		}
	}
}

// Run inserts batches until ctx is canceled, then makes a final attempt to
// insert everything still pending, bounded by ShutdownTimeout, and returns.
// Records pushed after Run returns are dropped.
func (w *Writer) Run(ctx context.Context) {
	ticker := time.NewTicker(w.cfg.FlushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			w.shutdown(ctx)
			return
		case <-w.wake:
		case <-ticker.C:
			w.mu.Lock()
			w.sealCurrentLocked()
			w.mu.Unlock()
		}
		w.insertReady(ctx)
	}
}

// sealCurrentLocked moves a partial current batch to the ready queue.
func (w *Writer) sealCurrentLocked() {
	if len(w.current) > 0 {
		w.ready = append(w.ready, batch{token: newToken(), records: w.current})
		w.current = nil
	}
}

// insertReady inserts ready batches, oldest first, retrying failures. It
// returns when the queue is empty or ctx is canceled.
func (w *Writer) insertReady(ctx context.Context) {
	for ctx.Err() == nil {
		w.mu.Lock()
		if len(w.ready) == 0 {
			w.mu.Unlock()
			return
		}
		b := w.ready[0]
		w.mu.Unlock()

		delay := min(w.cfg.RetryDelay, w.cfg.MaxRetryDelay)
		for attempt := 1; ; attempt++ {
			err := w.insert(ctx, b, w.cfg.InsertTimeout)
			if err == nil {
				w.finish(b, true)
				break
			}
			if ctx.Err() != nil {
				// Shutting down: leave the batch for the final flush.
				return
			}
			if attempt >= w.cfg.MaxAttempts {
				w.logger.Error("dropping flow records after repeated insert failures",
					slog.Int("records", len(b.records)),
					slog.Int("attempts", attempt),
					slog.Any("error", err))
				w.finish(b, false)
				break
			}
			w.logger.Warn("inserting flow records failed; will retry",
				slog.Int("records", len(b.records)),
				slog.Int("attempt", attempt),
				slog.Duration("retry_in", delay),
				slog.Any("error", err))
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			delay = min(delay*2, w.cfg.MaxRetryDelay)
		}
	}
}

// insert makes one attempt to insert b, recording any failure. An attempt
// interrupted because ctx was canceled (the writer is stopping) isn't a
// failure: the batch is tried again by the final flush.
func (w *Writer) insert(ctx context.Context, b batch, timeout time.Duration) error {
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := w.ins.InsertFlows(attemptCtx, b.token, b.records)
	if err != nil && (!errors.Is(err, context.Canceled) || ctx.Err() == nil) {
		w.failedInserts.Add(1)
		w.errMu.Lock()
		w.lastErr = err.Error()
		w.lastErrAt = time.Now()
		w.errMu.Unlock()
	}
	return err
}

// finish removes b, the oldest ready batch, after it was inserted or given
// up on, and wakes any Push waiting for room.
func (w *Writer) finish(b batch, inserted bool) {
	n := len(b.records)
	if inserted {
		w.written.Add(uint64(len(b.records)))
	} else {
		w.dropped.Add(uint64(len(b.records)))
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.ready[0] = batch{}
	w.ready = w.ready[1:]
	w.pending -= n
	if inserted && w.saturated {
		w.saturated = false
		w.logger.Info("flow storage caught up; no longer dropping flow records",
			slog.Uint64("dropped_total", w.dropped.Load()))
	}
	close(w.room)
	w.room = make(chan struct{})
}

// shutdown stops accepting records and tries once to insert everything
// still pending, within ShutdownTimeout.
func (w *Writer) shutdown(ctx context.Context) {
	w.mu.Lock()
	w.stopped = true
	w.sealCurrentLocked()
	close(w.room) // release any Push waiting for room
	w.room = make(chan struct{})
	w.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.cfg.ShutdownTimeout)
	defer cancel()
	for {
		w.mu.Lock()
		if len(w.ready) == 0 {
			w.mu.Unlock()
			return
		}
		b := w.ready[0]
		w.mu.Unlock()

		err := w.insert(ctx, b, w.cfg.InsertTimeout)
		if err != nil {
			w.logger.Error("dropping flow records at shutdown",
				slog.Int("records", len(b.records)),
				slog.Any("error", err))
		}
		w.finish(b, err == nil)
	}
}

// Stats returns the writer's counters.
func (w *Writer) Stats() WriterStats {
	w.mu.Lock()
	pending := w.pending
	w.mu.Unlock()
	w.errMu.Lock()
	defer w.errMu.Unlock()
	return WriterStats{
		Written:       w.written.Load(),
		Dropped:       w.dropped.Load(),
		FailedInserts: w.failedInserts.Load(),
		Pending:       pending,
		LastError:     w.lastErr,
		LastErrorTime: w.lastErrAt,
	}
}

// newToken returns a random batch identifier.
func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
