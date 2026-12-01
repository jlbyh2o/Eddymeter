package audit

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Store persists entries.
type Store interface {
	// Insert stores a normalized entry and returns its ID.
	Insert(ctx context.Context, e Entry) (int64, error)
	// List returns up to q.Limit entries matching a normalized query,
	// newest first: by time, then by ID, both descending.
	List(ctx context.Context, q Query) ([]Entry, error)
	// DeleteBefore deletes the entries older than t and returns how many
	// it deleted.
	DeleteBefore(ctx context.Context, t time.Time) (int64, error)
}

// Options configures a Service.
type Options struct {
	// RetentionDays returns how many days entries are kept. It defaults to
	// DefaultRetentionDays.
	RetentionDays func() int
	// Logger defaults to discarding.
	Logger *slog.Logger
	// Now returns the current time; it defaults to time.Now.
	Now func() time.Time
}

// pruneInterval is how often Run deletes entries past the retention period.
const pruneInterval = time.Hour

// Service records and lists audit entries. It is safe for concurrent use.
type Service struct {
	store         Store
	retentionDays func() int
	logger        *slog.Logger
	now           func() time.Time
}

// NewService returns a Service that uses store.
func NewService(store Store, opts Options) *Service {
	s := &Service{store: store, retentionDays: opts.RetentionDays, logger: opts.Logger, now: opts.Now}
	if s.retentionDays == nil {
		s.retentionDays = func() int { return DefaultRetentionDays }
	}
	if s.logger == nil {
		s.logger = slog.New(slog.DiscardHandler)
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// Record stores an entry. A zero Time means now. Text fields are cleaned up
// and cut to their limits; an action that is not a dotted lower-case code
// returns an error wrapping ErrInvalidAction.
func (s *Service) Record(ctx context.Context, e Entry) error {
	e, err := e.normalize(s.now())
	if err != nil {
		return err
	}
	if _, err := s.store.Insert(ctx, e); err != nil {
		return fmt.Errorf("record audit entry %s: %w", e.Action, err)
	}
	return nil
}

// List returns a page of entries matching q, newest first.
func (s *Service) List(ctx context.Context, q Query) (Page, error) {
	q = q.normalize()
	limit := q.Limit
	q.Limit++ // One more tells whether there is another page.
	entries, err := s.store.List(ctx, q)
	if err != nil {
		return Page{}, fmt.Errorf("list audit entries: %w", err)
	}
	page := Page{Entries: entries}
	if len(entries) > limit {
		page.Entries = entries[:limit]
		last := page.Entries[limit-1]
		page.Next = Cursor{Time: last.Time, ID: last.ID}
	}
	if page.Entries == nil {
		page.Entries = []Entry{}
	}
	return page, nil
}

// Prune deletes the entries older than the retention period.
func (s *Service) Prune(ctx context.Context) error {
	days := min(max(s.retentionDays(), MinRetentionDays), MaxRetentionDays)
	cutoff := s.now().AddDate(0, 0, -days)
	n, err := s.store.DeleteBefore(ctx, cutoff)
	if err != nil {
		return fmt.Errorf("delete old audit entries: %w", err)
	}
	if n > 0 {
		s.logger.Info("deleted old audit log entries", slog.Int64("count", n), slog.Int("retention_days", days))
	}
	return nil
}

// Run prunes old entries now and then every hour until ctx is canceled.
// Failures are logged.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(pruneInterval)
	defer ticker.Stop()
	for {
		if err := s.Prune(ctx); err != nil && ctx.Err() == nil {
			s.logger.Warn("audit log retention", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
