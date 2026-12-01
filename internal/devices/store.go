package devices

import (
	"context"
	"time"
)

// Store persists devices. Implementations return ErrNotFound for a missing
// device, ErrNameTaken when a name is already in use (compared without
// regard to case), and ErrWrongStatus when Update.IfStatus does not match.
type Store interface {
	// List returns every device, ordered by ID.
	List(ctx context.Context) ([]Device, error)
	// Get returns one device.
	Get(ctx context.Context, id uint32) (Device, error)
	// Record updates the protocol, last seen time, and rates of the sighted
	// devices that are stored, and adds the sightings marked New that are
	// not as pending devices. It never moves LastSeen backward and never
	// changes FirstSeen of a stored device. It returns the number of devices
	// added.
	Record(ctx context.Context, sightings []Sighting, now time.Time) (int, error)
	// Update changes a device's name, status, vendor hint, or direction
	// setting and sets UpdatedAt to now.
	Update(ctx context.Context, id uint32, update Update, now time.Time) (Device, error)
	// Delete removes a device.
	Delete(ctx context.Context, id uint32) error
}

// Update is a change to a device. Nil fields are left unchanged.
type Update struct {
	Name          *string
	Status        *Status
	VendorHint    *string
	DirectionFrom *DirectionFrom
	// IfStatus, when set, makes the update fail with ErrWrongStatus unless
	// the device currently has this status.
	IfStatus *Status
}
