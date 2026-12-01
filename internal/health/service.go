package health

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
)

// Devices lists devices with their live counters. *devices.Service
// implements it.
type Devices interface {
	List(ctx context.Context) ([]devices.View, error)
}

// Interfaces lists a device's interfaces with their roles.
// *interfaces.Service implements it.
type Interfaces interface {
	ListDevice(deviceID uint32) []interfaces.Interface
}

// Default Options values.
const (
	DefaultCacheFor     = time.Minute
	DefaultQueryTimeout = 15 * time.Second
)

// Options configure a Service. Zero fields take their defaults.
type Options struct {
	Devices    Devices
	Interfaces Interfaces
	// Conn is the ClickHouse connection whose database holds the flows
	// tables. Without one, reports have only the collector's counters.
	Conn driver.Conn
	// CacheFor is how long the traffic checks' results are reused. The
	// default is DefaultCacheFor.
	CacheFor time.Duration
	// QueryTimeout bounds one run of the traffic checks. The default is
	// DefaultQueryTimeout.
	QueryTimeout time.Duration
	// Logger receives query errors. The default is slog.Default().
	Logger *slog.Logger
	// Now returns the current time. The default is time.Now.
	Now func() time.Time
}

// Service reports device health.
type Service struct {
	opts Options
	log  *slog.Logger

	// read runs the traffic checks; nil without ClickHouse.
	read func(ctx context.Context, ids []uint32, now time.Time) (map[uint32]*deviceData, error)

	// mu guards checks, the latest run of the traffic checks, and
	// refreshing, which is closed when the run in progress ends.
	mu         sync.Mutex
	checks     *checkResult
	refreshing chan struct{}
}

// checkResult is one run of the traffic checks.
type checkResult struct {
	at      time.Time
	ids     map[uint32]struct{}
	devices map[uint32]*deviceData
	err     error
}

// ErrNotFound is returned for a device that doesn't exist.
var ErrNotFound = devices.ErrNotFound

// New returns a Service.
func New(opts Options) *Service {
	if opts.CacheFor <= 0 {
		opts.CacheFor = DefaultCacheFor
	}
	if opts.QueryTimeout <= 0 {
		opts.QueryTimeout = DefaultQueryTimeout
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Service{opts: opts, log: opts.Logger.With(slog.String("component", "health"))}
	if opts.Conn != nil {
		s.read = func(ctx context.Context, ids []uint32, now time.Time) (map[uint32]*deviceData, error) {
			return readChecks(ctx, opts.Conn, ids, now)
		}
	}
	return s
}

// Summaries returns the status of every approved device, by ID. Devices
// that are pending or ignored have none: their flows aren't stored.
func (s *Service) Summaries(ctx context.Context) (map[uint32]Summary, error) {
	views, err := s.opts.Devices.List(ctx)
	if err != nil {
		return nil, err
	}
	checks := s.runChecks(ctx, views)
	names := deviceNames(views)
	now := s.opts.Now().UTC()
	out := make(map[uint32]Summary, len(views))
	for _, v := range views {
		if v.Status != devices.StatusApproved {
			continue
		}
		sum, _ := evaluate(v, s.ifaces(v.ID), checks.forDevice(v.ID), checks.failed(), names, now)
		out[v.ID] = sum
	}
	return out, nil
}

// Report returns one device's health. A device that is not approved gets
// its collection counters and status, but no traffic checks or flow-rate
// history, since its flows aren't stored.
func (s *Service) Report(ctx context.Context, id uint32) (Report, error) {
	views, err := s.opts.Devices.List(ctx)
	if err != nil {
		return Report{}, err
	}
	var v devices.View
	found := false
	for _, d := range views {
		if d.ID == id {
			v, found = d, true
			break
		}
	}
	if !found {
		return Report{}, ErrNotFound
	}
	now := s.opts.Now().UTC()
	r := Report{Device: v}
	if v.Status != devices.StatusApproved {
		r.Summary, r.Hints = evaluate(v, nil, nil, false, nil, now)
		return r, nil
	}

	checks := s.runChecks(ctx, views)
	r.Summary, r.Hints = evaluate(v, s.ifaces(id), checks.forDevice(id), checks.failed(), deviceNames(views), now)
	if checks != nil {
		r.CheckedAt = checks.at
		r.Since = checks.at.Add(-HintWindow)
		r.ChecksFailed = checks.err != nil
		if d := checks.forDevice(id); d != nil {
			r.SamplingRates = d.sampling
		}
	}
	if s.opts.Conn != nil {
		qctx, cancel := context.WithTimeout(ctx, s.opts.QueryTimeout)
		defer cancel()
		rate, err := readFlowRate(qctx, s.opts.Conn, id, now)
		if err != nil {
			s.logError(err)
		}
		r.FlowRate = rate
	}
	return r, nil
}

func (s *Service) ifaces(id uint32) []interfaces.Interface {
	if s.opts.Interfaces == nil {
		return nil
	}
	return s.opts.Interfaces.ListDevice(id)
}

// runChecks returns the traffic checks for the approved devices in views.
// It returns nil without a ClickHouse connection, or if ctx ends while it
// waits for the first run.
//
// Requests never run the queries themselves: when the cached run is older
// than CacheFor, one background run starts and requests keep getting the
// cached run meanwhile. Only a request for a device the cached run doesn't
// cover, such as one just approved, waits for the new run.
func (s *Service) runChecks(ctx context.Context, views []devices.View) *checkResult {
	if s.read == nil {
		return nil
	}
	var ids []uint32
	for _, v := range views {
		if v.Status == devices.StatusApproved {
			ids = append(ids, v.ID)
		}
	}

	s.mu.Lock()
	now := s.opts.Now().UTC()
	c := s.checks
	covered := c != nil && c.covers(ids)
	if covered && now.Sub(c.at) < s.opts.CacheFor && now.Sub(c.at) >= 0 {
		s.mu.Unlock()
		return c
	}
	if s.refreshing == nil {
		done := make(chan struct{})
		s.refreshing = done
		// The run outlives the request that started it.
		go s.refresh(context.WithoutCancel(ctx), ids, done)
	}
	done := s.refreshing
	s.mu.Unlock()
	if covered {
		return c
	}
	select {
	case <-done:
	case <-ctx.Done():
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checks
}

// refresh runs the traffic checks for ids, caches the result, and closes
// done.
func (s *Service) refresh(ctx context.Context, ids []uint32, done chan struct{}) {
	now := s.opts.Now().UTC()
	c := &checkResult{at: now, ids: make(map[uint32]struct{}, len(ids))}
	for _, id := range ids {
		c.ids[id] = struct{}{}
	}
	if len(ids) > 0 {
		ctx, cancel := context.WithTimeout(ctx, s.opts.QueryTimeout)
		c.devices, c.err = s.read(ctx, ids, now)
		cancel()
		if c.err != nil {
			s.logError(c.err)
		}
	}
	s.mu.Lock()
	// A failed run is cached too, so a ClickHouse outage doesn't start a
	// run for every request.
	s.checks = c
	s.refreshing = nil
	s.mu.Unlock()
	close(done)
}

func (c *checkResult) covers(ids []uint32) bool {
	for _, id := range ids {
		if _, ok := c.ids[id]; !ok {
			return false
		}
	}
	return true
}

// failed reports whether the checks ran and failed.
func (c *checkResult) failed() bool { return c != nil && c.err != nil }

// forDevice returns what the checks found for a device: nil if they didn't
// run, and empty data if the device had no traffic.
func (c *checkResult) forDevice(id uint32) *deviceData {
	if c == nil || c.err != nil {
		return nil
	}
	if d := c.devices[id]; d != nil {
		return d
	}
	return &deviceData{}
}

func (s *Service) logError(err error) {
	if !errors.Is(err, context.Canceled) {
		s.log.Error("could not check device health", slog.Any("error", err))
	}
}

func deviceNames(views []devices.View) map[uint32]string {
	out := make(map[uint32]string, len(views))
	for _, v := range views {
		name := v.Name
		if name == "" {
			name = v.Addr.String()
		}
		out[v.ID] = name
	}
	return out
}
