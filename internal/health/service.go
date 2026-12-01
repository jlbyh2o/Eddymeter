package health

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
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

// Labels returns the current subnet labels. *labels.Service implements it.
type Labels interface {
	Snapshot() *labels.Snapshot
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
	// Labels are the subnet labels; HintPublicLANPrefixes doesn't suggest
	// prefixes they cover. Without them, it doesn't know which are.
	Labels Labels
	// Dismissals keeps the prefixes admins dismissed from
	// HintPublicLANPrefixes. Without it, nothing can be dismissed.
	Dismissals DismissalStore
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

	// read runs the traffic checks, and readLAN the LAN prefix check for
	// devices that derive direction from addresses; both nil without
	// ClickHouse.
	read    func(ctx context.Context, ids []uint32, now time.Time) (map[uint32]*deviceData, error)
	readLAN func(ctx context.Context, ids []uint32, now time.Time) (map[uint32]*lanPrefixes, error)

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
	// lanErr is set when the LAN prefix check failed; the other checks
	// still count.
	lanErr error
}

// ErrNotFound is returned for a device that doesn't exist.
var ErrNotFound = devices.ErrNotFound

// ErrNoDismissals is returned by DismissPrefix and RestorePrefix when the
// Service has no DismissalStore.
var ErrNoDismissals = errors.New("dismissed prefixes can't be stored")

// ValidationError reports invalid input. Message is meant for users.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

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
		s.readLAN = func(ctx context.Context, ids []uint32, now time.Time) (map[uint32]*lanPrefixes, error) {
			return readLANPrefixes(ctx, opts.Conn, ids, now)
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
	env := evalEnv{names: deviceNames(views), labels: s.labels(), now: s.opts.Now().UTC()}
	var dismissed map[uint32][]netip.Prefix
	if slices.ContainsFunc(views, fromAddresses) {
		dismissed = s.dismissed(ctx)
	}
	out := make(map[uint32]Summary, len(views))
	for _, v := range views {
		if v.Status != devices.StatusApproved {
			continue
		}
		env.dismissed = dismissed[v.ID]
		sum, _ := evaluate(v, s.ifaces(v.ID), checks.forDevice(v.ID), checks.failedFor(v), env)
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
		r.Summary, r.Hints = evaluate(v, nil, nil, false, evalEnv{now: now})
		return r, nil
	}

	checks := s.runChecks(ctx, views)
	env := evalEnv{names: deviceNames(views), labels: s.labels(), now: now}
	if v.DirectionFrom == devices.DirectionFromAddresses {
		env.dismissed = s.dismissed(ctx)[id]
		r.DismissedPrefixes = env.dismissed
	}
	r.Summary, r.Hints = evaluate(v, s.ifaces(id), checks.forDevice(id), checks.failedFor(v), env)
	if checks != nil {
		r.CheckedAt = checks.at
		r.Since = checks.at.Add(-HintWindow)
		r.ChecksFailed = checks.failedFor(v)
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

// DismissPrefix stops HintPublicLANPrefixes from suggesting a prefix for
// a device. It returns ErrNotFound for a device that doesn't exist.
func (s *Service) DismissPrefix(ctx context.Context, id uint32, p netip.Prefix) (netip.Prefix, error) {
	p, err := s.checkDismissal(ctx, id, p)
	if err != nil {
		return p, err
	}
	return p, s.opts.Dismissals.DismissPrefix(ctx, id, p, s.opts.Now().UTC())
}

// RestorePrefix undoes DismissPrefix, so the prefix can be suggested
// again. Restoring one that isn't dismissed is not an error.
func (s *Service) RestorePrefix(ctx context.Context, id uint32, p netip.Prefix) (netip.Prefix, error) {
	p, err := s.checkDismissal(ctx, id, p)
	if err != nil {
		return p, err
	}
	return p, s.opts.Dismissals.RestorePrefix(ctx, id, p)
}

// checkDismissal normalizes a prefix to dismiss or restore, and checks that
// the device exists.
func (s *Service) checkDismissal(ctx context.Context, id uint32, p netip.Prefix) (netip.Prefix, error) {
	if s.opts.Dismissals == nil {
		return p, ErrNoDismissals
	}
	n, err := labels.NormalizePrefix(p)
	if err != nil {
		return p, &ValidationError{Message: err.Error()}
	}
	p = n
	views, err := s.opts.Devices.List(ctx)
	if err != nil {
		return p, err
	}
	if !slices.ContainsFunc(views, func(v devices.View) bool { return v.ID == id }) {
		return p, ErrNotFound
	}
	return p, nil
}

// labels returns the current subnet labels, or nil without them.
func (s *Service) labels() *labels.Snapshot {
	if s.opts.Labels == nil {
		return nil
	}
	return s.opts.Labels.Snapshot()
}

// dismissed returns each device's dismissed prefixes. If they can't be
// read, it logs why and returns none: the hint then shows them again,
// which is better than failing the report.
func (s *Service) dismissed(ctx context.Context) map[uint32][]netip.Prefix {
	if s.opts.Dismissals == nil {
		return nil
	}
	out, err := s.opts.Dismissals.DismissedPrefixes(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.log.Error("could not read dismissed prefixes", slog.Any("error", err))
		}
		return nil
	}
	return out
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
	var ids, addrIDs []uint32
	for _, v := range views {
		if v.Status == devices.StatusApproved {
			ids = append(ids, v.ID)
			if v.DirectionFrom == devices.DirectionFromAddresses {
				addrIDs = append(addrIDs, v.ID)
			}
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
		go s.refresh(context.WithoutCancel(ctx), ids, addrIDs, done)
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

// refresh runs the traffic checks for ids, and the LAN prefix check for
// addrIDs, caches the result, and closes done.
func (s *Service) refresh(ctx context.Context, ids, addrIDs []uint32, done chan struct{}) {
	now := s.opts.Now().UTC()
	c := &checkResult{at: now, ids: make(map[uint32]struct{}, len(ids))}
	for _, id := range ids {
		c.ids[id] = struct{}{}
	}
	if len(ids) > 0 {
		qctx, cancel := context.WithTimeout(ctx, s.opts.QueryTimeout)
		c.devices, c.err = s.read(qctx, ids, now)
		cancel()
		if c.err != nil {
			s.logError(c.err)
		} else if len(addrIDs) > 0 && s.readLAN != nil {
			// The LAN prefix check gets its own time, and if it fails, the
			// other checks still count.
			qctx, cancel := context.WithTimeout(ctx, s.opts.QueryTimeout)
			var lan map[uint32]*lanPrefixes
			lan, c.lanErr = s.readLAN(qctx, addrIDs, now)
			cancel()
			if c.lanErr != nil {
				s.logError(c.lanErr)
			}
			if c.devices == nil && len(lan) > 0 {
				c.devices = make(map[uint32]*deviceData, len(lan))
			}
			for id, lp := range lan {
				d := c.devices[id]
				if d == nil {
					d = &deviceData{}
					c.devices[id] = d
				}
				d.lan = lp
			}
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

// failedFor reports whether the checks that apply to a device ran and
// failed: for a device that derives direction from addresses, that
// includes the LAN prefix check.
func (c *checkResult) failedFor(v devices.View) bool {
	return c.failed() || c != nil && c.lanErr != nil && fromAddresses(v)
}

// fromAddresses reports whether v is an approved device that derives
// direction from addresses.
func fromAddresses(v devices.View) bool {
	return v.Status == devices.StatusApproved && v.DirectionFrom == devices.DirectionFromAddresses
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
