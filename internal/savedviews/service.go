package savedviews

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Store persists views. Implementations return ErrNotFound for a missing
// view and the error from NameTaken when the owner already has a view with
// the name (ignoring letter case). Input is already validated.
type Store interface {
	// ListViews returns the views owned by userID and every shared view,
	// sorted by name ignoring letter case, then by ID.
	ListViews(ctx context.Context, userID int64) ([]View, error)
	// GetView returns a view.
	GetView(ctx context.Context, id int64) (View, error)
	// CreateView adds a view and returns it. It returns ErrLimit instead
	// if the owner already has limit views, counting atomically with the
	// insert.
	CreateView(ctx context.Context, v NewView, limit int, now time.Time) (View, error)
	// UpdateView changes a view. It calls check with the view as stored,
	// while no other change to it can run, and returns check's error
	// without changing anything if it fails.
	UpdateView(ctx context.Context, id int64, check func(View) error, u Update, now time.Time) (View, error)
	// DeleteView removes a view, checking it first like UpdateView.
	DeleteView(ctx context.Context, id int64, check func(View) error) error
}

// Options configures a Service.
type Options struct {
	// Now returns the current time; it defaults to time.Now.
	Now func() time.Time
}

// Service creates, changes, and lists views on behalf of users, enforcing
// who may see and change each one. It is safe for concurrent use.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService returns a Service that keeps views in store.
func NewService(store Store, opts Options) *Service {
	s := &Service{store: store, now: opts.Now}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// List returns the user's own views and every shared view, sorted by name.
func (s *Service) List(ctx context.Context, a Actor) ([]View, error) {
	return s.store.ListViews(ctx, a.UserID)
}

// Get returns a view the user can see.
func (s *Service) Get(ctx context.Context, a Actor, id int64) (View, error) {
	v, err := s.store.GetView(ctx, id)
	if err != nil {
		return View{}, err
	}
	if !v.VisibleTo(a) {
		return View{}, ErrNotFound
	}
	return v, nil
}

// Create saves a new view owned by the user. Any user can create views and
// share them.
func (s *Service) Create(ctx context.Context, a Actor, name string, shared bool, state []byte) (View, error) {
	name, err := CleanName(name)
	if err != nil {
		return View{}, err
	}
	state, err = ValidateState(state)
	if err != nil {
		return View{}, err
	}
	v, err := s.store.CreateView(ctx,
		NewView{Name: name, OwnerID: a.UserID, Shared: shared, State: state},
		MaxViewsPerOwner, s.now().UTC())
	if errors.Is(err, ErrLimit) {
		return View{}, invalid("you already have %d saved views, the most allowed; delete some first", MaxViewsPerOwner)
	}
	return v, err
}

// Update renames a view, replaces its state, or shares or unshares it.
func (s *Service) Update(ctx context.Context, a Actor, id int64, u Update) (View, error) {
	if u.Name != nil {
		name, err := CleanName(*u.Name)
		if err != nil {
			return View{}, err
		}
		u.Name = &name
	}
	if u.State != nil {
		state, err := ValidateState(u.State)
		if err != nil {
			return View{}, err
		}
		u.State = state
	}
	owned := false
	check := func(v View) error {
		if err := checkEditable(v, a); err != nil {
			return err
		}
		owned = v.OwnedBy(a.UserID)
		if u.Shared != nil && *u.Shared != v.Shared && !owned {
			return ErrShareOwnerOnly
		}
		return nil
	}
	v, err := s.store.UpdateView(ctx, id, check, u, s.now().UTC())
	if errors.Is(err, ErrNameTaken) && !owned {
		// Names are unique per owner; say whose name clashes.
		return View{}, &ConflictError{Message: fmt.Sprintf("the view's owner already has a view named %q", *u.Name)}
	}
	return v, err
}

// Delete removes a view.
func (s *Service) Delete(ctx context.Context, a Actor, id int64) error {
	return s.store.DeleteView(ctx, id, func(v View) error { return checkEditable(v, a) })
}

func checkEditable(v View, a Actor) error {
	if !v.VisibleTo(a) {
		return ErrNotFound
	}
	if !v.EditableBy(a) {
		return ErrForbidden
	}
	return nil
}
