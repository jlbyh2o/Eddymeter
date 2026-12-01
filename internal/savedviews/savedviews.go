// Package savedviews stores named Explore views.
//
// A view is the Explore page's URL state (filter, time range, grouping,
// metric, chart type, and so on) saved under a name. It belongs to the user
// who saved it and is either personal, seen only by its owner, or shared,
// seen by every user.
//
// Who may change a view:
//
//   - Its owner can rename it, save over it, share or unshare it, and
//     delete it.
//   - An admin can rename, save over, and delete any shared view, but only
//     its owner can stop sharing it (an admin who did would lose it).
//   - Nobody else can change it. A personal view is hidden from everyone but
//     its owner, so other users get ErrNotFound for it, not ErrForbidden.
//
// The state is stored as an opaque, versioned JSON object (see
// ValidateState). The server checks its shape and size but never runs it:
// the web UI turns it back into an Explore URL.
package savedviews

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits on views.
const (
	MaxNameLength    = 100      // characters
	MaxStateBytes    = 16 << 10 // bytes of compact JSON
	MaxViewsPerOwner = 1000
)

// View is a saved Explore view.
type View struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// OwnerID is the user who saved the view. It is nil for a shared view
	// whose owner's account was deleted.
	OwnerID *int64 `json:"owner_id"`
	Shared  bool   `json:"shared"`
	// State is the view state: a JSON object, see ValidateState.
	State     json.RawMessage `json:"state"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// OwnedBy reports whether userID owns the view.
func (v View) OwnedBy(userID int64) bool {
	return v.OwnerID != nil && *v.OwnerID == userID
}

// VisibleTo reports whether a user can see the view.
func (v View) VisibleTo(a Actor) bool {
	return v.Shared || v.OwnedBy(a.UserID)
}

// EditableBy reports whether a user can rename, save over, or delete the
// view. Only its owner can share or unshare it.
func (v View) EditableBy(a Actor) bool {
	return v.OwnedBy(a.UserID) || (a.Admin && v.Shared)
}

// Actor is the user making a request.
type Actor struct {
	UserID int64
	Admin  bool
}

// NewView holds the fields of a view to create.
type NewView struct {
	Name    string
	OwnerID int64
	Shared  bool
	State   json.RawMessage
}

// Update holds changes to a view. Nil fields are left unchanged.
type Update struct {
	Name   *string
	Shared *bool
	State  json.RawMessage
}

// Sentinel errors.
var (
	// ErrNotFound is returned for a view that doesn't exist or that the
	// user can't see.
	ErrNotFound = errors.New("saved view not found")
	// ErrForbidden is returned when a user can see a view but not change it.
	ErrForbidden = errors.New("only the view's owner or an admin can change a shared view")
	// ErrShareOwnerOnly is returned when someone other than a view's owner
	// tries to share or unshare it. It matches ErrForbidden with errors.Is.
	ErrShareOwnerOnly = &forbiddenError{"only the view's owner can share it or stop sharing it"}
	// ErrNameTaken is wrapped by the *ConflictError for a name in use.
	ErrNameTaken = errors.New("saved view name is taken")
	// ErrLimit is returned by Store.CreateView when the owner already has
	// the most views allowed.
	ErrLimit = errors.New("too many saved views")
)

type forbiddenError struct{ msg string }

func (e *forbiddenError) Error() string        { return e.msg }
func (e *forbiddenError) Is(target error) bool { return target == ErrForbidden }

// ValidationError reports invalid input. Message is meant for users.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// ConflictError reports a name that the view's owner already uses. Message
// is meant for users; it wraps ErrNameTaken.
type ConflictError struct {
	Message string
}

func (e *ConflictError) Error() string { return e.Message }
func (e *ConflictError) Unwrap() error { return ErrNameTaken }

// NameTaken returns the conflict error for a name already in use.
func NameTaken(name string) error {
	return &ConflictError{Message: fmt.Sprintf("a saved view named %q already exists", name)}
}

// NameKey returns the form of a name used to compare names ignoring letter
// case. One owner can't have two views with the same key. The PostgreSQL
// store saves it in its own column, so the database enforces the same rule
// as Go whatever its collation.
func NameKey(name string) string {
	return strings.ToLower(name)
}

// CleanName validates and trims a view name.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", invalid("enter a name for the view")
	case !utf8.ValidString(name):
		return "", invalid("the name is not valid text")
	case utf8.RuneCountInString(name) > MaxNameLength:
		return "", invalid("the name is longer than %d characters", MaxNameLength)
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", invalid("the name can't contain control characters such as line breaks")
	}
	return name, nil
}
