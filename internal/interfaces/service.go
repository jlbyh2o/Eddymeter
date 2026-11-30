package interfaces

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Default Options values.
const (
	DefaultSyncInterval = 30 * time.Second
	// DefaultMaxPending is the most interfaces with unsaved traffic at once.
	DefaultMaxPending = 4096
)

// Options configures a Service. Zero fields take their defaults.
type Options struct {
	// Store persists interfaces. It is required.
	Store Store
	// Logger receives sync errors. The default is slog.Default().
	Logger *slog.Logger
	// SyncInterval is how often traffic counters are saved and suggestions
	// updated. The default is DefaultSyncInterval.
	SyncInterval time.Duration
	// MaxPending bounds the interfaces with unsaved traffic; traffic on
	// further interfaces is dropped until the next sync. The default is
	// DefaultMaxPending.
	MaxPending int
	// Now returns the current time. The default is time.Now.
	Now func() time.Time
}

// Service discovers interfaces from flows, suggests their roles, and lets
// admins name them and set their roles. It is safe for concurrent use.
//
// Call Load before use, pass flows to Observe, and run Run in the
// background.
type Service struct {
	store        Store
	log          *slog.Logger
	syncInterval time.Duration
	maxPending   int
	now          func() time.Time

	// mu serializes writes and reloads. stale is set when a reload after a
	// write failed; the next write or sync reloads first.
	mu    sync.Mutex
	stale bool
	snap  atomic.Pointer[snapshot]
	roles atomic.Pointer[RoleSnapshot]

	// pending is the traffic observed since the last sync; dropped counts
	// the flows that did not fit.
	pendMu  sync.Mutex
	pending map[Key]*Activity
	dropped uint64
}

// snapshot is every interface at one point in time.
type snapshot struct {
	list  []Interface // ordered by device ID and ifIndex
	byKey map[Key]int
}

// New returns a Service. Call Load before using it.
func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.SyncInterval <= 0 {
		opts.SyncInterval = DefaultSyncInterval
	}
	if opts.MaxPending <= 0 {
		opts.MaxPending = DefaultMaxPending
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Service{
		store:        opts.Store,
		log:          opts.Logger.With(slog.String("component", "interfaces")),
		syncInterval: opts.SyncInterval,
		maxPending:   opts.MaxPending,
		now:          opts.Now,
		pending:      map[Key]*Activity{},
	}
	s.snap.Store(&snapshot{byKey: map[Key]int{}})
	s.roles.Store(newRoleSnapshot(0, nil))
	return s
}

// Load reads every interface from the store, updates suggestions, and
// replaces the in-memory copy.
func (s *Service) Load(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked(ctx)
}

// finalSyncTimeout bounds the sync Run makes when it stops.
const finalSyncTimeout = 5 * time.Second

// Run saves observed traffic and updates suggestions every sync interval
// until ctx is canceled, then saves the traffic one last time.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(s.syncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalSyncTimeout)
			s.logSyncError(s.Sync(final))
			cancel()
			return
		case <-ticker.C:
			s.logSyncError(s.Sync(ctx))
		}
	}
}

func (s *Service) logSyncError(err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		s.log.Error("could not save interface activity", slog.Any("error", err))
	}
}

// Sync saves the traffic observed since the last sync, updates
// suggestions, and reloads the interfaces. Run calls it; it is exported for
// tests and tools.
//
// The reload also picks up changes made elsewhere, such as the interfaces
// of a deleted device going away.
func (s *Service) Sync(ctx context.Context) error {
	s.pendMu.Lock()
	pending, dropped := s.pending, s.dropped
	s.pending, s.dropped = map[Key]*Activity{}, 0
	s.pendMu.Unlock()
	if dropped > 0 {
		s.log.Warn("too many interfaces at once; some traffic was not counted for suggestions",
			slog.Uint64("flows", dropped))
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(pending) > 0 {
		activity := make([]Activity, 0, len(pending))
		for _, a := range pending {
			activity = append(activity, *a)
		}
		slices.SortFunc(activity, func(a, b Activity) int { return compareKeys(a.Key, b.Key) })
		if err := s.store.RecordActivity(ctx, activity, s.now().UTC()); err != nil {
			// Keep the counts for the next sync.
			s.pendMu.Lock()
			for _, a := range activity {
				s.mergeLocked(a.Key, a.Stats, a.FirstSeen, a.LastSeen)
			}
			s.pendMu.Unlock()
			return fmt.Errorf("record interface activity: %w", err)
		}
	}
	return s.reloadLocked(ctx)
}

// reloadLocked reads every interface, saves the suggestions that changed,
// and replaces the in-memory copy. s.mu must be held.
func (s *Service) reloadLocked(ctx context.Context) error {
	list, err := s.store.List(ctx)
	if err != nil {
		s.stale = true
		return fmt.Errorf("load interfaces: %w", err)
	}
	if updates := suggestionChanges(list); len(updates) > 0 {
		if err := s.store.SaveSuggestions(ctx, updates); err != nil {
			s.stale = true
			return fmt.Errorf("save interface role suggestions: %w", err)
		}
		if list, err = s.store.List(ctx); err != nil {
			s.stale = true
			return fmt.Errorf("load interfaces: %w", err)
		}
	}
	s.publish(list)
	s.stale = false
	return nil
}

// suggestionChanges returns the suggestions that differ from what is
// stored, including interfaces whose role does not follow their suggestion
// as it should.
func suggestionChanges(list []Interface) []SuggestionUpdate {
	var out []SuggestionUpdate
	for _, in := range list {
		sg := Suggest(in)
		if sg != in.Suggestion || (in.RoleSource != SourceManual && in.Role != sg.Role) {
			out = append(out, SuggestionUpdate{Key: in.Key(), Suggestion: sg})
		}
	}
	return out
}

func (s *Service) publish(list []Interface) {
	slices.SortFunc(list, func(a, b Interface) int { return compareKeys(a.Key(), b.Key()) })
	snap := &snapshot{list: list, byKey: make(map[Key]int, len(list))}
	for i, in := range list {
		snap.byKey[in.Key()] = i
	}
	s.snap.Store(snap)

	entries := roleEntries(list)
	old := s.roles.Load()
	if old.version > 0 && slices.Equal(old.entries, entries) {
		return
	}
	s.roles.Store(newRoleSnapshot(old.version+1, entries))
	close(old.replaced)
}

func compareKeys(a, b Key) int {
	return cmp.Or(cmp.Compare(a.DeviceID, b.DeviceID), cmp.Compare(a.IfIndex, b.IfIndex))
}

// Roles returns the current names and roles of every interface.
func (s *Service) Roles() *RoleSnapshot { return s.roles.Load() }

// List returns every interface, ordered by device ID and ifIndex.
func (s *Service) List() []Interface {
	return slices.Clone(s.snap.Load().list)
}

// ListDevice returns a device's interfaces, ordered by ifIndex.
func (s *Service) ListDevice(deviceID uint32) []Interface {
	list := s.snap.Load().list
	start, _ := slices.BinarySearchFunc(list, deviceID, func(in Interface, id uint32) int {
		return cmp.Compare(in.DeviceID, id)
	})
	end := start
	for end < len(list) && list[end].DeviceID == deviceID {
		end++
	}
	return slices.Clone(list[start:end])
}

// Get returns one interface.
func (s *Service) Get(key Key) (Interface, bool) {
	snap := s.snap.Load()
	i, ok := snap.byKey[key]
	if !ok {
		return Interface{}, false
	}
	return snap.list[i], true
}

// Rename sets the name an admin gives an interface; an empty name removes
// it. The new name may change the interface's suggested role.
func (s *Service) Rename(ctx context.Context, key Key, name string) (Interface, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return Interface{}, err
	}
	return s.write(ctx, key, func(now time.Time) (Interface, error) {
		return s.store.SetName(ctx, key, name, now)
	})
}

// SetRole sets an interface's role as an admin's choice. Suggestions never
// change it. Setting the suggested role confirms the suggestion.
func (s *Service) SetRole(ctx context.Context, key Key, role Role) (Interface, error) {
	if !role.Valid() {
		return Interface{}, &ValidationError{Message: `the role must be "wan", "lan", or "ignore"`}
	}
	return s.write(ctx, key, func(now time.Time) (Interface, error) {
		return s.store.SetRole(ctx, key, role, now)
	})
}

// ClearRole removes an admin's role from an interface. It takes its
// suggested role, still to be confirmed, or becomes unassigned.
func (s *Service) ClearRole(ctx context.Context, key Key) (Interface, error) {
	return s.write(ctx, key, func(now time.Time) (Interface, error) {
		return s.store.ClearRole(ctx, key, now)
	})
}

// AcceptSuggestions confirms every suggested role of a device's interfaces
// that have carried traffic and returns how many it confirmed. Interfaces
// without traffic, such as unused ports found by SNMP, can't affect totals
// and keep following their suggestions.
func (s *Service) AcceptSuggestions(ctx context.Context, deviceID uint32) (int, error) {
	var n int
	_, err := s.write(ctx, Key{}, func(now time.Time) (Interface, error) {
		var err error
		n, err = s.store.AcceptSuggestions(ctx, deviceID, now)
		return Interface{}, err
	})
	return n, err
}

// ApplySNMP stores what a successful SNMP poll found on a device (see
// Store.ApplySNMP). Interfaces found by SNMP are listed even if they haven't
// carried flows. SNMP names never replace names an admin gave, and the
// suggestions they lead to never replace roles an admin set.
func (s *Service) ApplySNMP(ctx context.Context, deviceID uint32, found []SNMPData) error {
	_, err := s.write(ctx, Key{}, func(now time.Time) (Interface, error) {
		return Interface{}, s.store.ApplySNMP(ctx, deviceID, found, now)
	})
	return err
}

// write runs a change with s.mu held and then reloads, so suggestions
// follow the change and readers see it. If the reload fails, the change
// still stands: the error is logged, the next write or sync reloads, and
// the interface as the store returned it is returned. The reload is not
// canceled with the request, so a client that hangs up doesn't leave the
// copy out of date.
func (s *Service) write(ctx context.Context, key Key, change func(now time.Time) (Interface, error)) (Interface, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale {
		if err := s.reloadLocked(ctx); err != nil {
			return Interface{}, err
		}
	}
	in, err := change(s.now().UTC().Truncate(time.Microsecond))
	if err != nil {
		return Interface{}, err
	}
	if err := s.reloadLocked(context.WithoutCancel(ctx)); err != nil {
		s.log.Error("interface saved, but reloading interfaces failed; retrying at the next sync",
			slog.Any("error", err))
		return in, nil
	}
	if fresh, ok := s.Get(key); ok {
		return fresh, nil
	}
	return in, nil
}
