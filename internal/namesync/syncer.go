package namesync

import (
	"context"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Eddymeter/internal/query"
)

// Default Options values.
const (
	DefaultDebounce = time.Second
	DefaultRetryMin = time.Second
	DefaultRetryMax = time.Minute
)

// syncTimeout bounds one sync of one dictionary.
const syncTimeout = 2 * time.Minute

// Options configures a Syncer. Zero fields take their defaults.
type Options struct {
	// Conn is the ClickHouse connection, whose default database holds the
	// flows table. It is required.
	Conn driver.Conn
	// Username and Password are the ClickHouse credentials the dictionaries
	// use to read their tables: normally the ones Conn connects with.
	Username string
	Password string
	// Sources are where the names come from.
	Sources Sources
	// Logger receives sync errors. The default is slog.Default().
	Logger *slog.Logger
	// Debounce is how long a dictionary waits after a change before it
	// syncs, so a burst of changes is copied once. The default is
	// DefaultDebounce.
	Debounce time.Duration
	// RetryMin and RetryMax bound the delay before retrying a failed sync;
	// it doubles after each failure. The defaults are DefaultRetryMin and
	// DefaultRetryMax.
	RetryMin time.Duration
	RetryMax time.Duration
	// Now returns the current time. The default is time.Now.
	Now func() time.Time
}

// Status is the sync state of one dictionary.
type Status struct {
	// Dictionary is the dictionary's name, such as "dict_devices".
	Dictionary string `json:"dictionary"`
	// Rows is the number of rows copied by the last successful sync.
	Rows int `json:"rows"`
	// SyncedAt is when the last successful sync finished; zero if none has.
	SyncedAt time.Time `json:"synced_at,omitzero"`
	// Error is why the latest sync failed, or "" if it succeeded. The
	// dictionary keeps the names of the last successful sync meanwhile.
	Error string `json:"error,omitempty"`
	// FailedAt is when the latest failure happened; zero if the latest
	// sync succeeded.
	FailedAt time.Time `json:"failed_at,omitzero"`
}

// Syncer keeps the name dictionaries in ClickHouse up to date. Create it
// with New and run Run in the background. Its methods are safe for
// concurrent use.
type Syncer struct {
	w        writer
	feeds    []*feed
	log      *slog.Logger
	debounce time.Duration
	retryMin time.Duration
	retryMax time.Duration
	now      func() time.Time

	mu     sync.Mutex
	status map[string]*Status
}

// feed is one dictionary and where its rows come from.
type feed struct {
	dict *dictionary
	// load returns the current rows as one slice per column, the number of
	// rows, and a channel closed when they change.
	load func() (columns []any, rows int, changed <-chan struct{})
	// loggedAt is when a failure was last logged above debug level. It is
	// guarded by Syncer.mu.
	loggedAt time.Time
}

// New returns a Syncer. It doesn't connect to ClickHouse until Run.
func New(opts Options) *Syncer {
	return newSyncer(&chWriter{conn: opts.Conn, user: opts.Username, password: opts.Password}, opts)
}

func newSyncer(w writer, opts Options) *Syncer {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Debounce <= 0 {
		opts.Debounce = DefaultDebounce
	}
	if opts.RetryMin <= 0 {
		opts.RetryMin = DefaultRetryMin
	}
	if opts.RetryMax < opts.RetryMin {
		opts.RetryMax = max(DefaultRetryMax, opts.RetryMin)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Syncer{
		w:        w,
		log:      opts.Logger.With(slog.String("component", "namesync")),
		debounce: opts.Debounce,
		retryMin: opts.RetryMin,
		retryMax: opts.RetryMax,
		now:      opts.Now,
		status:   make(map[string]*Status, len(dictionaries)),
	}
	src := opts.Sources
	loads := []func() ([]any, int, <-chan struct{}){
		columnsOf(src.Devices, func(rows []Device) []any {
			ids, names := make([]uint64, len(rows)), make([]string, len(rows))
			addrs, dirs := make([]netip.Addr, len(rows)), make([]string, len(rows))
			for i, r := range rows {
				ids[i], names[i], addrs[i], dirs[i] = uint64(r.ID), r.Name, ipv6(r.Addr), r.DirectionFrom
			}
			return []any{ids, names, addrs, dirs}
		}),
		columnsOf(src.Interfaces, func(rows []Interface) []any {
			devs, idx := make([]uint32, len(rows)), make([]uint32, len(rows))
			names, descs, roles := make([]string, len(rows)), make([]string, len(rows)), make([]string, len(rows))
			for i, r := range rows {
				devs[i], idx[i], names[i], descs[i], roles[i] = r.DeviceID, r.IfIndex, r.Name, r.Description, r.Role
			}
			return []any{devs, idx, names, descs, roles}
		}),
		columnsOf(withInternalNetworks(src.Subnets), func(rows []Subnet) []any {
			prefixes, ids, scopes := make([]string, len(rows)), make([]uint32, len(rows)), make([]uint8, len(rows))
			for i, r := range rows {
				prefixes[i], ids[i], scopes[i] = prefixKey(r.Prefix), r.LabelID, query.ScopeExternal
				if r.Internal {
					scopes[i] = query.ScopeInternal
				}
			}
			return []any{prefixes, ids, scopes}
		}),
		columnsOf(src.Labels, func(rows []Label) []any {
			ids, names := make([]uint64, len(rows)), make([]string, len(rows))
			for i, r := range rows {
				ids[i], names[i] = uint64(r.ID), r.Name
			}
			return []any{ids, names}
		}),
		columnsOf(src.ASNames, func(rows []AS) []any {
			ids, names := make([]uint64, len(rows)), make([]string, len(rows))
			for i, r := range rows {
				ids[i], names[i] = uint64(r.Number), r.Name
			}
			return []any{ids, names}
		}),
	}
	for i, d := range dictionaries {
		s.feeds = append(s.feeds, &feed{dict: d, load: loads[i]})
		s.status[d.name] = &Status{Dictionary: d.name}
	}
	return s
}

// columnsOf adapts a Watch to a feed's load function. A nil Watch yields no
// rows and never changes.
func columnsOf[T any](w Watch[T], columns func([]T) []any) func() ([]any, int, <-chan struct{}) {
	return func() ([]any, int, <-chan struct{}) {
		if w == nil {
			return columns(nil), 0, nil
		}
		rows, changed := w()
		return columns(rows), len(rows), changed
	}
}

// Status returns the sync state of every dictionary.
func (s *Syncer) Status() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Status, 0, len(s.feeds))
	for _, f := range s.feeds {
		out = append(out, *s.status[f.dict.name])
	}
	return out
}

// Run creates the dictionaries, copies every source, and keeps copying them
// as they change until ctx is canceled. Each dictionary syncs on its own,
// so one that fails doesn't hold up the others.
func (s *Syncer) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, f := range s.feeds {
		wg.Go(func() { s.run(ctx, f) })
	}
	wg.Wait()
}

func (s *Syncer) run(ctx context.Context, f *feed) {
	created := false
	delay := s.retryMin
	for {
		columns, rows, changed := f.load()
		err := s.sync(ctx, f, &created, columns, rows)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.failed(f, err)
			if !sleep(ctx, delay) {
				return
			}
			delay = min(2*delay, s.retryMax)
			continue
		}
		s.synced(f, rows)
		delay = s.retryMin

		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
		if !sleep(ctx, s.debounce) {
			return
		}
	}
}

func (s *Syncer) sync(ctx context.Context, f *feed, created *bool, columns []any, rows int) error {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	if !*created {
		// Created once per process, so a new Eddymeter version or a
		// changed ClickHouse password takes effect at startup.
		if err := s.w.create(ctx, f.dict); err != nil {
			return err
		}
		*created = true
	}
	return s.w.replace(ctx, f.dict, columns, rows)
}

func (s *Syncer) synced(f *feed, rows int) {
	s.mu.Lock()
	st := s.status[f.dict.name]
	recovered := st.Error != ""
	st.Rows, st.SyncedAt, st.Error, st.FailedAt = rows, s.now(), "", time.Time{}
	s.mu.Unlock()
	if recovered {
		s.log.Info("name dictionary synced again", slog.String("dictionary", f.dict.name), slog.Int("rows", rows))
	} else {
		s.log.Debug("name dictionary synced", slog.String("dictionary", f.dict.name), slog.Int("rows", rows))
	}
}

// failureLogInterval is how often a dictionary that keeps failing logs a
// warning; the retries in between are logged at debug level.
const failureLogInterval = 10 * time.Minute

func (s *Syncer) failed(f *feed, err error) {
	now := s.now()
	s.mu.Lock()
	st := s.status[f.dict.name]
	first := st.Error == ""
	st.Error, st.FailedAt = err.Error(), now
	level := slog.LevelDebug
	switch {
	case first:
		level = slog.LevelError
		f.loggedAt = now
	case now.Sub(f.loggedAt) >= failureLogInterval:
		level = slog.LevelWarn
		f.loggedAt = now
	}
	s.mu.Unlock()
	s.log.Log(context.Background(), level, "could not sync name dictionary; retrying",
		slog.String("dictionary", f.dict.name), slog.Any("error", err))
}

// sleep waits for d or until ctx is canceled, and reports whether d passed.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
