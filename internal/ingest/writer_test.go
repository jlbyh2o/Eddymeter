package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// fakeInserter records inserted batches. If insert is set, it decides each
// attempt's result.
type fakeInserter struct {
	mu       sync.Mutex
	attempts []attempt
	inserted [][]flow.Record
	insert   func(ctx context.Context, n int) error
}

type attempt struct {
	token string
	size  int
}

func (f *fakeInserter) InsertFlows(ctx context.Context, token string, records []flow.Record) error {
	f.mu.Lock()
	f.attempts = append(f.attempts, attempt{token, len(records)})
	n := len(f.attempts)
	insert := f.insert
	f.mu.Unlock()

	if insert != nil {
		if err := insert(ctx, n); err != nil {
			return err
		}
	}
	f.mu.Lock()
	f.inserted = append(f.inserted, records)
	f.mu.Unlock()
	return nil
}

func (f *fakeInserter) batchSizes() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	sizes := make([]int, len(f.inserted))
	for i, b := range f.inserted {
		sizes[i] = len(b)
	}
	return sizes
}

func (f *fakeInserter) attemptList() []attempt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]attempt(nil), f.attempts...)
}

func records(n int) []flow.Record {
	rs := make([]flow.Record, n)
	for i := range rs {
		rs[i].Bytes = uint64(i + 1)
	}
	return rs
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// startWriter runs w until the returned stop function is called; stop waits
// for Run to return.
func startWriter(t *testing.T, w *Writer) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("Run did not return after cancel")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

// eventually polls cond until it is true or a deadline passes.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestWriterFlushesFullBatchesImmediately(t *testing.T) {
	ins := &fakeInserter{}
	w := NewWriter(ins, WriterConfig{BatchSize: 10, FlushInterval: time.Hour}, discardLogger())
	stop := startWriter(t, w)

	w.Push(records(7))
	w.Push(records(18))
	eventually(t, "two full batches", func() bool { return equalInts(ins.batchSizes(), []int{10, 10}) })

	stop()
	if got := ins.batchSizes(); !equalInts(got, []int{10, 10, 5}) {
		t.Errorf("batches = %v, want [10 10 5] (the rest at shutdown)", got)
	}
	st := w.Stats()
	if st.Written != 25 || st.Dropped != 0 || st.Pending != 0 {
		t.Errorf("stats = %+v, want 25 written, none dropped or pending", st)
	}
}

func TestWriterFlushesOnInterval(t *testing.T) {
	ins := &fakeInserter{}
	w := NewWriter(ins, WriterConfig{BatchSize: 1000, FlushInterval: 10 * time.Millisecond}, discardLogger())
	startWriter(t, w)

	w.Push(records(3))
	eventually(t, "a partial batch", func() bool { return equalInts(ins.batchSizes(), []int{3}) })

	w.Push(records(2))
	eventually(t, "a second partial batch", func() bool { return equalInts(ins.batchSizes(), []int{3, 2}) })
}

func TestWriterStoresRecordsUnchanged(t *testing.T) {
	ins := &fakeInserter{}
	w := NewWriter(ins, WriterConfig{BatchSize: 2}, discardLogger())
	startWriter(t, w)

	in := []flow.Record{{Bytes: 1500, Packets: 1, SamplingRate: 100}, {Bytes: 40, Packets: 1}}
	w.Push(in)
	in[0].Bytes = 0 // the caller may reuse its slice once Push returns
	eventually(t, "the batch", func() bool { return len(ins.batchSizes()) == 1 })

	got := ins.inserted[0]
	if got[0].Bytes != 1500 || got[0].Packets != 1 || got[0].SamplingRate != 100 || got[1].Bytes != 40 {
		t.Errorf("inserted %+v, want the pushed records unchanged and unscaled", got)
	}
}

func TestWriterDropsWhenFull(t *testing.T) {
	release := make(chan struct{})
	ins := &fakeInserter{insert: func(ctx context.Context, _ int) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	w := NewWriter(ins, WriterConfig{
		BatchSize:  10,
		MaxPending: 30,
		MaxBlock:   20 * time.Millisecond,
	}, discardLogger())
	startWriter(t, w)

	w.Push(records(10)) // first batch, stuck in the inserter
	eventually(t, "the first insert attempt", func() bool { return len(ins.attemptList()) == 1 })

	start := time.Now()
	w.Push(records(35)) // 20 fit, 15 are dropped after MaxBlock
	if waited := time.Since(start); waited < 20*time.Millisecond {
		t.Errorf("Push returned after %v, want it to wait MaxBlock for room", waited)
	}
	if st := w.Stats(); st.Pending != 30 || st.Dropped != 15 {
		t.Fatalf("stats = %+v, want 30 pending and 15 dropped", st)
	}

	// Still full: further records are dropped without waiting.
	w.cfg.MaxBlock = time.Hour
	w.Push(records(5))
	if st := w.Stats(); st.Dropped != 20 {
		t.Fatalf("dropped = %d, want 20", st.Dropped)
	}

	// Once inserts succeed, Push accepts records again.
	close(release)
	eventually(t, "the backlog to drain", func() bool { return w.Stats().Pending == 0 })
	w.Push(records(4))
	if st := w.Stats(); st.Dropped != 20 || st.Pending != 4 {
		t.Errorf("stats = %+v, want 4 pending and still 20 dropped", st)
	}
}

func TestWriterBackpressureWaitsForRoom(t *testing.T) {
	release := make(chan struct{})
	ins := &fakeInserter{insert: func(ctx context.Context, _ int) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	w := NewWriter(ins, WriterConfig{
		BatchSize:  10,
		MaxPending: 10,
		MaxBlock:   time.Minute,
	}, discardLogger())
	startWriter(t, w)

	w.Push(records(10))
	eventually(t, "the first insert attempt", func() bool { return len(ins.attemptList()) == 1 })

	go func() {
		time.Sleep(20 * time.Millisecond)
		close(release)
	}()
	w.Push(records(10)) // blocks until the first batch is inserted
	if st := w.Stats(); st.Dropped != 0 {
		t.Errorf("dropped = %d, want Push to wait for room instead", st.Dropped)
	}
	eventually(t, "both batches", func() bool { return w.Stats().Written == 20 })
}

func TestWriterRetriesWithSameToken(t *testing.T) {
	ins := &fakeInserter{insert: func(_ context.Context, n int) error {
		if n <= 2 {
			return errors.New("connection refused")
		}
		return nil
	}}
	w := NewWriter(ins, WriterConfig{
		BatchSize:  5,
		RetryDelay: time.Millisecond,
	}, discardLogger())
	startWriter(t, w)

	w.Push(records(5))
	eventually(t, "the batch to be written", func() bool { return w.Stats().Written == 5 })

	attempts := ins.attemptList()
	if len(attempts) != 3 {
		t.Fatalf("attempts = %d, want 3", len(attempts))
	}
	for _, a := range attempts[1:] {
		if a.token != attempts[0].token || a.token == "" {
			t.Errorf("retry token %q, want the first attempt's %q", a.token, attempts[0].token)
		}
	}
	st := w.Stats()
	if st.FailedInserts != 2 || st.Dropped != 0 || st.LastError != "connection refused" || st.LastErrorTime.IsZero() {
		t.Errorf("stats = %+v, want 2 failed inserts with the last error recorded", st)
	}
}

func TestWriterGivesUpAfterMaxAttempts(t *testing.T) {
	ins := &fakeInserter{insert: func(context.Context, int) error { return errors.New("bad data") }}
	w := NewWriter(ins, WriterConfig{
		BatchSize:   5,
		MaxAttempts: 3,
		RetryDelay:  time.Millisecond,
	}, discardLogger())
	startWriter(t, w)

	w.Push(records(5))
	eventually(t, "the batch to be dropped", func() bool { return w.Stats().Dropped == 5 })
	st := w.Stats()
	if st.FailedInserts != 3 || st.Written != 0 || st.Pending != 0 {
		t.Errorf("stats = %+v, want 3 failed inserts and nothing pending", st)
	}
}

func TestWriterTokensDifferPerBatch(t *testing.T) {
	ins := &fakeInserter{}
	w := NewWriter(ins, WriterConfig{BatchSize: 2}, discardLogger())
	startWriter(t, w)

	w.Push(records(4))
	eventually(t, "two batches", func() bool { return len(ins.batchSizes()) == 2 })
	a := ins.attemptList()
	if a[0].token == a[1].token {
		t.Errorf("both batches used token %q", a[0].token)
	}
}

func TestWriterShutdownFlushesAndStopsAccepting(t *testing.T) {
	ins := &fakeInserter{}
	w := NewWriter(ins, WriterConfig{BatchSize: 100, FlushInterval: time.Hour}, discardLogger())
	stop := startWriter(t, w)

	w.Push(records(7))
	stop()
	if got := ins.batchSizes(); !equalInts(got, []int{7}) {
		t.Errorf("batches = %v, want [7] flushed at shutdown", got)
	}

	w.Push(records(3))
	if st := w.Stats(); st.Dropped != 3 || st.Pending != 0 {
		t.Errorf("stats = %+v, want records pushed after shutdown dropped", st)
	}
}

func TestWriterShutdownRetriesInFlightBatch(t *testing.T) {
	// The first attempt hangs until shutdown cancels it; the final flush
	// then inserts the batch.
	ins := &fakeInserter{insert: func(ctx context.Context, n int) error {
		if n == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}}
	w := NewWriter(ins, WriterConfig{BatchSize: 5}, discardLogger())
	stop := startWriter(t, w)

	w.Push(records(5))
	eventually(t, "the first insert attempt", func() bool { return len(ins.attemptList()) == 1 })
	stop()

	st := w.Stats()
	if st.Written != 5 || st.Dropped != 0 || st.FailedInserts != 0 || st.LastError != "" {
		t.Errorf("stats = %+v, want the batch written at shutdown and no failure recorded", st)
	}
	if a := ins.attemptList(); len(a) != 2 || a[0].token != a[1].token {
		t.Errorf("attempts = %+v, want a retry with the same token", a)
	}
}

func TestWriterShutdownIsBounded(t *testing.T) {
	ins := &fakeInserter{insert: func(ctx context.Context, _ int) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	w := NewWriter(ins, WriterConfig{
		BatchSize:       5,
		FlushInterval:   time.Hour,
		ShutdownTimeout: 20 * time.Millisecond,
	}, discardLogger())
	stop := startWriter(t, w)

	w.Push(records(12))
	start := time.Now()
	stop()
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("shutdown took %v", elapsed)
	}
	if st := w.Stats(); st.Dropped != 12 || st.Pending != 0 {
		t.Errorf("stats = %+v, want all 12 records dropped", st)
	}
}

func TestWriterReleasesBlockedPushAtShutdown(t *testing.T) {
	ins := &fakeInserter{insert: func(ctx context.Context, _ int) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	w := NewWriter(ins, WriterConfig{
		BatchSize:       5,
		MaxPending:      5,
		MaxBlock:        time.Hour,
		ShutdownTimeout: 10 * time.Millisecond,
	}, discardLogger())
	stop := startWriter(t, w)

	w.Push(records(5))
	pushed := make(chan struct{})
	go func() {
		w.Push(records(5))
		close(pushed)
	}()
	time.Sleep(10 * time.Millisecond)
	stop()
	select {
	case <-pushed:
	case <-time.After(5 * time.Second):
		t.Fatal("Push still blocked after shutdown")
	}
	if st := w.Stats(); st.Dropped != 10 {
		t.Errorf("dropped = %d, want 10", st.Dropped)
	}
}
