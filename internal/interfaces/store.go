package interfaces

import (
	"context"
	"time"
)

// Store persists interfaces. Implementations return ErrNotFound for a
// missing interface and ErrNameTaken when another interface of the same
// device has the name (compared without regard to case). Input is already
// validated.
type Store interface {
	// List returns every interface, ordered by device ID and ifIndex.
	List(ctx context.Context) ([]Interface, error)
	// RecordActivity adds traffic counts to interfaces, adding the
	// interfaces it doesn't have. It never moves LastSeen backward and never
	// changes FirstSeen of a stored interface. Activity for a device that
	// doesn't exist (it was deleted) is skipped.
	RecordActivity(ctx context.Context, activity []Activity, now time.Time) error
	// SaveSuggestions sets interfaces' suggestions. An interface without a
	// manual role takes the suggested role, with source SourceSuggested, or
	// becomes unassigned if there is no suggestion. Missing interfaces are
	// skipped.
	SaveSuggestions(ctx context.Context, updates []SuggestionUpdate) error
	// SetName sets an interface's name ("" removes it) and sets UpdatedAt to
	// now.
	SetName(ctx context.Context, key Key, name string, now time.Time) (Interface, error)
	// SetRole sets an interface's role, with source SourceManual, and sets
	// UpdatedAt to now. role must be valid.
	SetRole(ctx context.Context, key Key, role Role, now time.Time) (Interface, error)
	// ClearRole removes an admin's role: the interface takes its suggested
	// role, or becomes unassigned. It sets UpdatedAt to now.
	ClearRole(ctx context.Context, key Key, now time.Time) (Interface, error)
	// AcceptSuggestions makes every suggested role of a device manual and
	// returns how many there were.
	AcceptSuggestions(ctx context.Context, deviceID uint32, now time.Time) (int, error)
}
