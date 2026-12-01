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

	// mu serializes runs of the traffic checks and guards checks.
	mu     sync.Mutex
	checks *checkResult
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
	return &Service{opts: opts, log: opts.Logger.With(slog.String("component", "health"))}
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
		sum, _ := evaluate(v, s.ifaces(v.ID), checks.forDevice(v.ID), names, now)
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
		r.Summary, r.Hints = evaluate(v, nil, nil, nil, now)
		return r, nil
	}

	checks := s.runChecks(ctx, views)
	r.Summary, r.Hints = evaluate(v, s.ifaces(id), checks.forDevice(id), deviceNames(views), now)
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

// runChecks returns the traffic checks for the approved devices in views,
// running them again if the cached run is older than CacheFor or misses a
// device. It returns nil without a ClickHouse connection.
func (s *Service) runChecks(ctx context.Context, views []devices.View) *checkResult {
	if s.opts.Conn == nil {
		return nil
	}
	var ids []uint32
	for _, v := range views {
		if v.Status == devices.StatusApproved {
			ids = append(ids, v.ID)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now().UTC()
	if c := s.checks; c != nil && now.Sub(c.at) < s.opts.CacheFor && now.Sub(c.at) >= 0 && c.covers(ids) {
		return c
	}
	if len(ids) == 0 {
		return &checkResult{at: now}
	}
	qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.opts.QueryTimeout)
	defer cancel()
	data, err := readChecks(qctx, s.opts.Conn, ids, now)
	if err != nil {
		s.logError(err)
	}
	c := &checkResult{at: now, ids: make(map[uint32]struct{}, len(ids)), devices: data, err: err}
	for _, id := range ids {
		c.ids[id] = struct{}{}
	}
	// A failed run is cached too, so a ClickHouse outage doesn't make every
	// request wait for a query timeout.
	s.checks = c
	return c
}

func (c *checkResult) covers(ids []uint32) bool {
	for _, id := range ids {
		if _, ok := c.ids[id]; !ok {
			return false
		}
	}
	return true
}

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
