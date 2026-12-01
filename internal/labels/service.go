package labels

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Store persists labels. Implementations return ErrNotFound for a missing
// label, the error from NameTaken when a name is in use (ignoring letter
// case), and the error from CIDRTaken when a network belongs to another
// label. Input is already validated and normalized.
type Store interface {
	// ListLabels returns every label with its networks.
	ListLabels(ctx context.Context) ([]Label, error)
	// CreateLabel adds a label and returns its ID.
	CreateLabel(ctx context.Context, l NewLabel, now time.Time) (uint32, error)
	// UpdateLabel changes a label. A non-nil u.CIDRs replaces its networks.
	UpdateLabel(ctx context.Context, id uint32, u Update, now time.Time) error
	// DeleteLabel removes a label and its networks.
	DeleteLabel(ctx context.Context, id uint32) error
}

// Options configures a Service.
type Options struct {
	Logger *slog.Logger
	// Now returns the current time; it defaults to time.Now.
	Now func() time.Time
}

// Service creates, changes, and looks up labels. Reads use the current
// in-memory Snapshot; writes go to the Store and then replace the snapshot.
// It is safe for concurrent use.
type Service struct {
	store  Store
	logger *slog.Logger
	now    func() time.Time

	mu sync.Mutex // serializes writes and reloads
	// stale is set when a write succeeded but reloading the snapshot after
	// it failed. The next write, or Run, reloads first. Guarded by mu.
	stale bool
	snap  atomic.Pointer[Snapshot]
}

// staleRetryInterval is how often Run retries a failed reload.
const staleRetryInterval = 10 * time.Second

// NewService returns a Service with no labels loaded. Call Load before
// serving lookups.
func NewService(store Store, opts Options) *Service {
	s := &Service{store: store, logger: opts.Logger, now: opts.Now}
	if s.logger == nil {
		s.logger = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.snap.Store(newSnapshot(0, nil))
	return s
}

// Load reads every label from the store and replaces the snapshot.
func (s *Service) Load(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked(ctx)
}

// Run retries reloading the snapshot after a failed reload until ctx is
// canceled.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(staleRetryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			if err := s.refreshLocked(ctx); err != nil {
				s.logger.Warn("subnet labels are out of date", slog.Any("error", err))
			}
			s.mu.Unlock()
		}
	}
}

func (s *Service) reloadLocked(ctx context.Context) error {
	labels, err := s.store.ListLabels(ctx)
	if err != nil {
		return fmt.Errorf("load subnet labels: %w", err)
	}
	old := s.snap.Load()
	s.snap.Store(newSnapshot(old.version+1, labels))
	close(old.replaced)
	s.stale = false
	return nil
}

// refreshLocked reloads the snapshot if an earlier reload failed, so that
// writes check conflicts against current data.
func (s *Service) refreshLocked(ctx context.Context) error {
	if !s.stale {
		return nil
	}
	return s.reloadLocked(ctx)
}

// Snapshot returns the current labels.
func (s *Service) Snapshot() *Snapshot { return s.snap.Load() }

// List returns every label, sorted by name ignoring letter case.
func (s *Service) List() []Label { return s.Snapshot().List() }

// Get returns the label with an ID.
func (s *Service) Get(id uint32) (Label, bool) { return s.Snapshot().Get(id) }

// LookupByName returns the label with a name, ignoring letter case.
func (s *Service) LookupByName(name string) (Label, bool) { return s.Snapshot().LookupByName(name) }

// CIDRs returns the networks of the label with an ID.
func (s *Service) CIDRs(id uint32) []netip.Prefix { return s.Snapshot().CIDRs(id) }

// Match returns the label of an address (the most specific match).
func (s *Service) Match(addr netip.Addr) (Match, bool) { return s.Snapshot().Match(addr) }

// Create adds a label.
func (s *Service) Create(ctx context.Context, nl NewLabel) (Label, error) {
	var err error
	if nl.Name, err = cleanName(nl.Name); err != nil {
		return Label{}, err
	}
	if nl.Description, err = cleanDescription(nl.Description); err != nil {
		return Label{}, err
	}
	if nl.CIDRs, err = cleanCIDRs(nl.CIDRs); err != nil {
		return Label{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(ctx); err != nil {
		return Label{}, err
	}
	if err := s.checkConflicts(0, nl.Name, nl.CIDRs); err != nil {
		return Label{}, err
	}
	now := s.now().UTC()
	id, err := s.store.CreateLabel(ctx, nl, now)
	if err != nil {
		return Label{}, err
	}
	return s.afterWrite(ctx, Label{
		ID:          id,
		Name:        nl.Name,
		Description: nl.Description,
		Internal:    nl.internal(),
		CIDRs:       nl.CIDRs,
		CreatedAt:   now,
		UpdatedAt:   now,
	}), nil
}

// Update changes a label's name, description, internal flag, or networks.
func (s *Service) Update(ctx context.Context, id uint32, u Update) (Label, error) {
	if u.Name != nil {
		name, err := cleanName(*u.Name)
		if err != nil {
			return Label{}, err
		}
		u.Name = &name
	}
	if u.Description != nil {
		desc, err := cleanDescription(*u.Description)
		if err != nil {
			return Label{}, err
		}
		u.Description = &desc
	}
	if u.CIDRs != nil {
		cidrs, err := cleanCIDRs(u.CIDRs)
		if err != nil {
			return Label{}, err
		}
		u.CIDRs = cidrs
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(ctx); err != nil {
		return Label{}, err
	}
	return s.updateLocked(ctx, id, u)
}

func (s *Service) updateLocked(ctx context.Context, id uint32, u Update) (Label, error) {
	l, ok := s.Snapshot().Get(id)
	if !ok {
		return Label{}, ErrNotFound
	}
	name := ""
	if u.Name != nil {
		name = *u.Name
	}
	if err := s.checkConflicts(id, name, u.CIDRs); err != nil {
		return Label{}, err
	}
	now := s.now().UTC()
	if err := s.store.UpdateLabel(ctx, id, u, now); err != nil {
		return Label{}, err
	}
	if u.Name != nil {
		l.Name = *u.Name
	}
	if u.Description != nil {
		l.Description = *u.Description
	}
	if u.Internal != nil {
		l.Internal = *u.Internal
	}
	if u.CIDRs != nil {
		l.CIDRs = u.CIDRs
	}
	l.UpdatedAt = now
	return s.afterWrite(ctx, l), nil
}

// AddCIDR adds a network to a label. Adding a network the label already
// has changes nothing.
func (s *Service) AddCIDR(ctx context.Context, id uint32, p netip.Prefix) (Label, error) {
	p, err := NormalizePrefix(p)
	if err != nil {
		return Label{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(ctx); err != nil {
		return Label{}, err
	}
	l, ok := s.Snapshot().Get(id)
	if !ok {
		return Label{}, ErrNotFound
	}
	if slices.Contains(l.CIDRs, p) {
		return l, nil
	}
	cidrs, err := cleanCIDRs(append(l.CIDRs, p))
	if err != nil {
		return Label{}, err
	}
	return s.updateLocked(ctx, id, Update{CIDRs: cidrs})
}

// RemoveCIDR removes a network from a label. A label keeps at least one
// network; delete the label to remove its last one.
func (s *Service) RemoveCIDR(ctx context.Context, id uint32, p netip.Prefix) (Label, error) {
	p, err := NormalizePrefix(p)
	if err != nil {
		return Label{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(ctx); err != nil {
		return Label{}, err
	}
	l, ok := s.Snapshot().Get(id)
	if !ok {
		return Label{}, ErrNotFound
	}
	i := slices.Index(l.CIDRs, p)
	if i < 0 {
		return Label{}, &NotFoundError{Message: fmt.Sprintf("%s is not one of the networks of %q", p, l.Name)}
	}
	if len(l.CIDRs) == 1 {
		return Label{}, invalid("%s is the only network of %q; delete the label instead", p, l.Name)
	}
	return s.updateLocked(ctx, id, Update{CIDRs: slices.Delete(l.CIDRs, i, i+1)})
}

// Delete removes a label. Saved filters that refer to it stop matching it.
func (s *Service) Delete(ctx context.Context, id uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.DeleteLabel(ctx, id); err != nil {
		return err
	}
	s.afterWrite(ctx, Label{})
	return nil
}

// checkConflicts reports a name or network that another label already
// uses, according to the snapshot, so the error can name the other label.
// The store's unique constraints remain the final check. An empty name or
// nil cidrs skip that check.
func (s *Service) checkConflicts(id uint32, name string, cidrs []netip.Prefix) error {
	snap := s.Snapshot()
	if name != "" {
		if other, ok := snap.LookupByName(name); ok && other.ID != id {
			return NameTaken(other.Name)
		}
	}
	for _, p := range cidrs {
		if owner, ok := snap.Owner(p); ok && owner != id {
			return CIDRTaken(p, snap.Name(owner))
		}
	}
	return nil
}

// afterWrite reloads the snapshot after a successful write and returns the
// label as stored. If the reload fails, the write still stands: the error is
// logged, the snapshot is marked stale for the next write or Run to reload,
// and fallback (the label as written) is returned. The reload is not
// canceled with the request, so a client that hangs up doesn't leave the
// snapshot out of date.
func (s *Service) afterWrite(ctx context.Context, fallback Label) Label {
	if err := s.reloadLocked(context.WithoutCancel(ctx)); err != nil {
		s.stale = true
		s.logger.Error("subnet label saved, but reloading labels failed; retrying in the background",
			slog.Any("error", err))
		return fallback
	}
	if l, ok := s.Snapshot().Get(fallback.ID); ok {
		return l
	}
	return fallback
}
