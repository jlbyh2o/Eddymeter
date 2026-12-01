package snmp

import (
	"context"
	"net/netip"
	"time"
)

// Stored is a device's SNMP settings as stored. The community and keys are
// sealed with a secrets.Box; nil means not set.
type Stored struct {
	DeviceID      uint32
	Enabled       bool
	Port          uint16
	Target        netip.Addr
	Version       Version
	SecurityLevel SecurityLevel
	Username      string
	AuthProtocol  AuthProtocol
	PrivProtocol  PrivProtocol
	Community     []byte
	AuthKey       []byte
	PrivKey       []byte
	Status        Status
	// UpdatedAt is when the settings were last saved.
	UpdatedAt time.Time
}

// Store persists SNMP settings. Implementations return ErrNotConfigured for
// a device without settings.
type Store interface {
	// Get returns a device's settings.
	Get(ctx context.Context, deviceID uint32) (Stored, error)
	// List returns every device's settings, ordered by device ID.
	List(ctx context.Context) ([]Stored, error)
	// Save adds or replaces a device's settings, keeping its status except
	// for System, which is cleared: new settings may reach another agent.
	// It returns ErrNoDevice if the device doesn't exist.
	Save(ctx context.Context, s Stored) error
	// Delete removes a device's settings.
	Delete(ctx context.Context, deviceID uint32) error
	// SaveStatus records the outcome of a poll, unless the settings were
	// saved again (their UpdatedAt changed) or removed since the poll began.
	SaveStatus(ctx context.Context, deviceID uint32, settingsUpdated time.Time, status Status) error
}
