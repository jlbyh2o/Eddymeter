package health

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
)

// fakeReader stands in for the ClickHouse checks. Each run reports device 1
// with no WAN interface and waits for release, if set.
type fakeReader struct {
	runs    atomic.Int32
	release chan struct{}
	err     error
}

func (f *fakeReader) read(ctx context.Context, ids []uint32, _ time.Time) (map[uint32]*deviceData, error) {
	f.runs.Add(1)
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	out := map[uint32]*deviceData{}
	for _, id := range ids {
		out[id] = &deviceData{traffic: []pairTraffic{{1, 2, 100}}}
	}
	return out, nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTestService(views fakeDevices, f *fakeReader, clk *clock) *Service {
	ifaces := fakeInterfaces{}
	for _, v := range views {
		ifaces[v.ID] = []interfaces.Interface{iface(v.ID, 1, "a", interfaces.RoleLAN), iface(v.ID, 2, "b", interfaces.RoleLAN)}
	}
	s := New(Options{Devices: views, Interfaces: ifaces, Now: clk.Now, Logger: slog.New(slog.DiscardHandler)})
	s.read = f.read
	return s
}

// waitIdle waits until no run of the checks is in progress.
func waitIdle(t *testing.T, s *Service) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		idle := s.refreshing == nil
		s.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the checks are still running")
}

func TestChecksAreCachedAndRefreshedInTheBackground(t *testing.T) {
	clk := &clock{t: testNow}
	f := &fakeReader{}
	views := fakeDevices{approved(1, "R", testNow)}
	s := newTestService(views, f, clk)
	ctx := context.Background()

	// The first request waits for the first run.
	sums, err := s.Summaries(ctx)
	if err != nil || sums[1].Status != StatusWarning || f.runs.Load() != 1 {
		t.Fatalf("Summaries = %+v, %v after %d runs; want a warning after one run", sums, err, f.runs.Load())
	}
	// Within CacheFor, the result is reused.
	clk.Add(30 * time.Second)
	if _, err := s.Report(ctx, 1); err != nil || f.runs.Load() != 1 {
		t.Fatalf("Report: %v after %d runs; want the cached run", err, f.runs.Load())
	}

	// Once it is stale, requests get the stale result right away while one
	// new run goes on in the background.
	clk.Add(time.Minute)
	f.release = make(chan struct{})
	for range 3 {
		r, err := s.Report(ctx, 1)
		if err != nil || hasKind(r.Hints, HintNoWAN) == nil || !r.CheckedAt.Equal(testNow) {
			t.Fatalf("Report = %+v, %v; want the stale result", r, err)
		}
	}
	close(f.release)
	waitIdle(t, s)
	if f.runs.Load() != 2 {
		t.Errorf("%d runs, want 2", f.runs.Load())
	}
	r, err := s.Report(ctx, 1)
	if err != nil || !r.CheckedAt.Equal(testNow.Add(90*time.Second)) {
		t.Errorf("Report = %+v, %v; want the new run", r, err)
	}
}

func TestChecksWaitForANewDevice(t *testing.T) {
	clk := &clock{t: testNow}
	f := &fakeReader{}
	views := fakeDevices{approved(1, "R", testNow)}
	s := newTestService(views, f, clk)
	ctx := context.Background()
	if _, err := s.Summaries(ctx); err != nil {
		t.Fatal(err)
	}

	// A device the cached run doesn't cover waits for a new run, even
	// within CacheFor, but gives up when the request ends.
	s.opts.Devices = append(views, approved(2, "S", testNow))
	s.opts.Interfaces.(fakeInterfaces)[2] = []interfaces.Interface{iface(2, 1, "a", interfaces.RoleLAN), iface(2, 2, "b", interfaces.RoleLAN)}
	f.release = make(chan struct{})
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	r, err := s.Report(cctx, 2)
	if err != nil || len(r.Hints) != 0 || !r.CheckedAt.IsZero() {
		t.Errorf("Report with a canceled request = %+v, %v; want no checks", r, err)
	}
	close(f.release)
	r, err = s.Report(ctx, 2)
	if err != nil || hasKind(r.Hints, HintNoWAN) == nil {
		t.Errorf("Report = %+v, %v; want the new device checked", r, err)
	}
}

func TestFailedChecksMakeAWarning(t *testing.T) {
	clk := &clock{t: testNow}
	f := &fakeReader{err: errors.New("ClickHouse is down")}
	s := newTestService(fakeDevices{approved(1, "R", testNow), {Device: devices.Device{ID: 2, Status: devices.StatusIgnored}}}, f, clk)
	sums, err := s.Summaries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) != 1 || sums[1].Status != StatusWarning || len(sums[1].Reasons) != 1 {
		t.Errorf("summaries %+v, want a warning about the checks", sums)
	}
	// The failure is cached like a result.
	if _, err := s.Summaries(context.Background()); err != nil || f.runs.Load() != 1 {
		t.Errorf("%d runs, want 1", f.runs.Load())
	}
}
