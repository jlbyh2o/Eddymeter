package storage

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"time"
)

// DefaultCacheFor is how long the Service reuses a measurement.
const DefaultCacheFor = time.Minute

// measureTimeout bounds a measurement, which requests share.
const measureTimeout = 30 * time.Second

// Retention is how long flow data is kept, in days.
type Retention struct {
	FlowDays   int `json:"flow_days"`
	HourlyDays int `json:"hourly_days"`
}

// Report is the storage report shown to admins.
type Report struct {
	// MeasuredAt is when the sizes were read.
	MeasuredAt time.Time  `json:"measured_at"`
	Flows      TableUsage `json:"flows"`
	Hourly     TableUsage `json:"hourly"`
	// OtherClickHouseBytes is the size of the other tables in
	// Flowalyzer's ClickHouse database.
	OtherClickHouseBytes uint64 `json:"other_clickhouse_bytes"`
	// PostgresBytes is the size of Flowalyzer's PostgreSQL database, or
	// nil if it couldn't be read.
	PostgresBytes *uint64 `json:"postgres_bytes"`
	// Disk is the ClickHouse data disk, or nil if unknown.
	Disk *Disk `json:"disk"`
	// Days are the sizes of the last days' flow data, oldest first.
	Days   []Day  `json:"days"`
	Growth Growth `json:"growth"`
	// Retention is the saved retention the projection is for.
	Retention Retention `json:"retention"`
	// Projection is nil until the growth is known.
	Projection *Projection `json:"projection"`
	// Warnings are Warning constants; empty when all is well.
	Warnings []string `json:"warnings"`
}

// Options configure a Service.
type Options struct {
	// ClickHouse is the flow database.
	ClickHouse *sql.DB
	// PostgresSize returns the size of the PostgreSQL database; it may be
	// nil.
	PostgresSize func(ctx context.Context) (uint64, error)
	// Retention returns the saved retention.
	Retention func() Retention
	// Logger logs a PostgreSQL size that can't be read; it defaults to
	// slog.Default.
	Logger *slog.Logger
	// Now returns the current time; it defaults to time.Now.
	Now func() time.Time
	// CacheFor is how long a measurement is reused; it defaults to
	// DefaultCacheFor.
	CacheFor time.Duration
	// read replaces ReadClickHouse, for tests.
	read func(ctx context.Context, now time.Time) (ClickHouseUsage, error)
}

// Service reports disk usage. Measurements are cached briefly, and
// requests that arrive during a measurement share it, so pages that poll
// it don't each scan the system tables; the projection and warnings always
// use the current retention.
type Service struct {
	opts Options

	mu       sync.Mutex
	measured measurement
	// inflight is the measurement in progress, or nil.
	inflight *measureCall
}

type measureCall struct {
	done chan struct{}
	m    measurement
	err  error
}

type measurement struct {
	at       time.Time
	ch       ClickHouseUsage
	postgres *uint64
}

// New returns a Service.
func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.CacheFor == 0 {
		opts.CacheFor = DefaultCacheFor
	}
	if opts.read == nil {
		db := opts.ClickHouse
		opts.read = func(ctx context.Context, now time.Time) (ClickHouseUsage, error) {
			return ReadClickHouse(ctx, db, now)
		}
	}
	return &Service{opts: opts}
}

// Report measures disk usage, or reuses a recent measurement, and projects
// it for the saved retention.
func (s *Service) Report(ctx context.Context) (Report, error) {
	m, err := s.measure(ctx)
	if err != nil {
		return Report{}, err
	}
	var ret Retention
	if s.opts.Retention != nil {
		ret = s.opts.Retention()
	}
	r := Report{
		MeasuredAt:           m.at.UTC(),
		Flows:                m.ch.Flows,
		Hourly:               m.ch.Hourly,
		OtherClickHouseBytes: m.ch.OtherBytes,
		PostgresBytes:        m.postgres,
		Disk:                 m.ch.Disk,
		Days:                 m.ch.Days,
		Growth:               m.ch.Growth(),
		Retention:            ret,
	}
	if r.Days == nil {
		r.Days = []Day{}
	}
	if r.Growth.Known() {
		p := Project(r.Growth, ret.FlowDays, ret.HourlyDays, r.Flows.Bytes+r.Hourly.Bytes)
		r.Projection = &p
	}
	r.Warnings = Warnings(r.Disk, r.Projection)
	return r, nil
}

// measure returns a recent measurement, waits for the one in progress, or
// measures.
func (s *Service) measure(ctx context.Context) (measurement, error) {
	s.mu.Lock()
	now := s.opts.Now()
	if !s.measured.at.IsZero() && now.Sub(s.measured.at) < s.opts.CacheFor && !now.Before(s.measured.at) {
		m := s.measured
		s.mu.Unlock()
		return m, nil
	}
	if c := s.inflight; c != nil {
		s.mu.Unlock()
		select {
		case <-c.done:
			return c.m, c.err
		case <-ctx.Done():
			return measurement{}, ctx.Err()
		}
	}
	c := &measureCall{done: make(chan struct{})}
	s.inflight = c
	s.mu.Unlock()

	// The measurement is shared, so one request giving up doesn't fail
	// the others.
	mctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), measureTimeout)
	c.m, c.err = s.read(mctx, now)
	cancel()

	s.mu.Lock()
	if c.err == nil {
		s.measured = c.m
	}
	s.inflight = nil
	s.mu.Unlock()
	close(c.done)
	return c.m, c.err
}

func (s *Service) read(ctx context.Context, now time.Time) (measurement, error) {
	ch, err := s.opts.read(ctx, now)
	if err != nil {
		return measurement{}, err
	}
	m := measurement{at: now, ch: ch}
	if s.opts.PostgresSize != nil {
		if n, err := s.opts.PostgresSize(ctx); err == nil {
			m.postgres = &n
		} else {
			s.opts.Logger.Warn("read PostgreSQL database size", slog.Any("error", err))
		}
	}
	return m, nil
}
