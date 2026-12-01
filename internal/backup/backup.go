// Package backup writes and restores configuration backups.
//
// A backup is one JSON file holding everything an admin configured: the
// settings, users (with their password hashes and two-factor state), devices
// with their interfaces, SNMP settings, and dismissed internal-network
// suggestions, subnet labels, saved views, and an uploaded TLS certificate. It does not hold flow data, sessions, the
// audit log, or downloaded reference data.
//
// Secrets that Eddymeter keeps encrypted with the install's own key (see
// secrets.Box) are decrypted and encrypted again under a passphrase the admin
// chooses when downloading the backup: TOTP keys, SNMP communities and keys,
// the TLS private key, and reference data credentials. Password hashes are
// encrypted with them, so the file alone gives nothing to guess passwords
// against offline. The install's key
// file is never written to a backup, so the file alone doesn't reveal them.
// The passphrase also authenticates the rest of the file, so a backup that
// was changed after it was written is rejected.
//
// A backup is restored only on a fresh install, before the first admin
// account exists, so there is never anything to merge. Restore checks the
// whole file first and then writes everything in one PostgreSQL
// transaction, keeping every ID, so devices, interfaces, SNMP settings,
// users, and saved views stay linked exactly as they were.
//
// # File format
//
//	{
//	  "format": "eddymeter-config-backup",
//	  "version": 1,
//	  "eddymeter_version": "1.2.0",
//	  "created_at": "2026-01-02T03:04:05Z",
//	  "encryption": {"kdf": "argon2id", "salt": "...", "memory_kib": 65536,
//	    "iterations": 3, "parallelism": 4, "cipher": "aes-256-gcm",
//	    "key_check": "..."},
//	  "data": {...},
//	  "secrets": "..."
//	}
//
// data holds the configuration in plain JSON (see Data). secrets is the
// secrets (see Secrets) as JSON, encrypted with AES-256-GCM under a key
// derived from the passphrase with Argon2id; its associated data binds it to
// the header and to data (ignoring whitespace), so a changed file is
// rejected. key_check tells a wrong passphrase apart from a changed file.
//
// version is the version of data and secrets. A newer release that changes
// them bumps it and migrates older backups when it reads them (see
// migrations); a backup from a newer version is rejected.
package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/settings"
)

// Format is the value of a backup's "format" member.
const Format = "eddymeter-config-backup"

// Version is the version of the backup layout this release writes. Backups
// of this or an earlier version can be restored.
const Version = 1

// MaxFileBytes is the largest backup file that is accepted.
const MaxFileBytes = 20 << 20

// MinPassphraseLength is the shortest passphrase, in characters.
const MinPassphraseLength = 12

// MaxPassphraseLength is the longest passphrase, in bytes.
const MaxPassphraseLength = 1024

// Errors returned by Service.
var (
	// ErrSetupComplete is returned by Check and Restore once an account
	// exists: a backup is restored only on a fresh install.
	ErrSetupComplete = errors.New("a backup can be restored only before the first admin account is created")
	// ErrWrongPassphrase is returned for a passphrase that doesn't match
	// the backup.
	ErrWrongPassphrase = errors.New("the passphrase is wrong")
	// ErrTampered is returned for a backup whose contents were changed
	// after it was written, or that is damaged.
	ErrTampered = errors.New("the backup file was changed after it was written, or is damaged; restore an unchanged copy")
	// ErrBusy is returned while another backup is being checked or
	// restored.
	ErrBusy = errors.New("another backup is being checked or restored; try again in a moment")
)

// ValidationError reports a backup that can't be restored, or input that
// is invalid, such as a short passphrase. Its message is meant for users.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// file is a backup file's outer layout, which every version shares.
type file struct {
	Format           string          `json:"format"`
	Version          int             `json:"version"`
	EddymeterVersion string          `json:"eddymeter_version"`
	CreatedAt        string          `json:"created_at"`
	Encryption       encryption      `json:"encryption"`
	Data             json.RawMessage `json:"data"`
	Secrets          []byte          `json:"secrets"`
	// LegacyVersion is EddymeterVersion in a version 1 backup made before
	// the project was renamed; see legacyFormat.
	LegacyVersion string `json:"flowalyzer_version,omitempty"`
}

// Data is the configuration in a backup, in the current version's layout.
type Data struct {
	// Settings holds every settings section. Secret settings are in
	// Secrets.
	Settings settings.Settings `json:"settings"`
	// RequireTwoFactor is whether an admin requires two-factor for every
	// user.
	RequireTwoFactor bool          `json:"require_two_factor"`
	Users            []User        `json:"users"`
	Devices          []Device      `json:"devices"`
	SubnetLabels     []SubnetLabel `json:"subnet_labels"`
	SavedViews       []SavedView   `json:"saved_views"`
	// IDSequences holds the last ID assigned in each table, by table name,
	// so IDs of deleted devices, views, and so on are not reused after a
	// restore: flows and links may still refer to them.
	IDSequences map[string]int64 `json:"id_sequences,omitempty"`
	// TLSCertificate is the certificate an admin uploaded, if any. A
	// self-signed certificate is not backed up; the new install has its
	// own.
	TLSCertificate *TLSCertificate `json:"tls_certificate,omitempty"`
}

// User is an account.
type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	// PasswordHash is stored with the secrets (Secrets.PasswordHashes), not
	// in the plain part of the file.
	PasswordHash string     `json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
	// TwoFactor is set if the user signs in with a TOTP code. The TOTP key
	// is in Secrets.
	TwoFactor *TwoFactor `json:"two_factor,omitempty"`
}

// TwoFactor is a user's two-factor state.
type TwoFactor struct {
	EnabledAt *time.Time `json:"enabled_at,omitempty"`
	// LastStep is the last TOTP time step whose code was accepted.
	LastStep      int64          `json:"last_step"`
	RecoveryCodes []RecoveryCode `json:"recovery_codes"`
}

// RecoveryCode is a recovery code's SHA-256 hash.
type RecoveryCode struct {
	Hash   []byte     `json:"hash"`
	UsedAt *time.Time `json:"used_at,omitempty"`
}

// Device is a flow exporter with its interfaces and SNMP settings.
type Device struct {
	ID         uint32 `json:"id"`
	Address    string `json:"address"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	VendorHint string `json:"vendor_hint"`
	// DirectionFrom is "addresses" for a device that derives direction
	// from addresses; "" (left out) means "interfaces", so backups of
	// devices with the default read the same in earlier releases.
	DirectionFrom string      `json:"direction_from,omitempty"`
	Protocol      string      `json:"protocol"`
	FirstSeen     time.Time   `json:"first_seen"`
	LastSeen      time.Time   `json:"last_seen"`
	CreatedAt     time.Time   `json:"created_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
	Interfaces    []Interface `json:"interfaces"`
	// SNMP is set if SNMP polling is set up. Its secrets are in Secrets.
	SNMP *DeviceSNMP `json:"snmp,omitempty"`
	// DismissedPrefixes are the prefixes an admin dismissed from the
	// device's suggestion to add internal networks. Left out when there
	// are none, as in backups from before they existed.
	DismissedPrefixes []DismissedPrefix `json:"dismissed_prefixes,omitempty"`
}

// DismissedPrefix is a prefix dismissed from a device's suggestion to add
// internal networks.
type DismissedPrefix struct {
	Prefix      string    `json:"prefix"`
	DismissedAt time.Time `json:"dismissed_at"`
}

// Interface is one of a device's interfaces. The SNMP fields are what the
// last SNMP poll found; they may be left out, and the next poll fills them
// in again.
type Interface struct {
	IfIndex          uint32     `json:"ifindex"`
	Name             string     `json:"name"`
	SNMPName         *string    `json:"snmp_name,omitempty"`
	SNMPDescription  *string    `json:"snmp_description,omitempty"`
	SNMPSpeed        *int64     `json:"snmp_speed,omitempty"`
	Role             string     `json:"role,omitempty"`
	RoleSource       string     `json:"role_source,omitempty"`
	SuggestedRole    string     `json:"suggested_role,omitempty"`
	SuggestionReason string     `json:"suggestion_reason,omitempty"`
	Flows            int64      `json:"flows"`
	Bytes            int64      `json:"bytes"`
	PublicBytes      int64      `json:"public_bytes"`
	PrivateBytes     int64      `json:"private_bytes"`
	ClassifiedFlows  int64      `json:"classified_flows"`
	FirstSeen        *time.Time `json:"first_seen,omitempty"`
	LastSeen         *time.Time `json:"last_seen,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// DeviceSNMP is a device's SNMP settings, without its secrets.
type DeviceSNMP struct {
	Enabled bool   `json:"enabled"`
	Version string `json:"version"`
	Port    int    `json:"port"`
	// Target is the address to poll; "" means the device's address.
	Target        string    `json:"target,omitempty"`
	SecurityLevel string    `json:"security_level,omitempty"`
	Username      string    `json:"username,omitempty"`
	AuthProtocol  string    `json:"auth_protocol,omitempty"`
	PrivProtocol  string    `json:"priv_protocol,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// SubnetLabel is a subnet label and its networks.
type SubnetLabel struct {
	ID          int32  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Internal is false for a label whose networks are external; nil
	// (left out) means they are internal, as in backups from before the
	// flag existed.
	Internal  *bool     `json:"internal,omitempty"`
	CIDRs     []string  `json:"cidrs"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SavedView is a saved Explore view.
type SavedView struct {
	ID int64 `json:"id"`
	// OwnerID is nil for a shared view whose owner was deleted.
	OwnerID   *int64          `json:"owner_id"`
	Name      string          `json:"name"`
	Shared    bool            `json:"shared"`
	State     json.RawMessage `json:"state"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// TLSCertificate is an uploaded certificate chain, leaf first. Its private
// key is in Secrets.
type TLSCertificate struct {
	CertificatePEM string `json:"certificate_pem"`
}

// Secrets are the values encrypted under the passphrase.
type Secrets struct {
	// TOTP holds each two-factor user's TOTP key, by user ID.
	TOTP map[int64][]byte `json:"totp,omitempty"`
	// SNMP holds each device's SNMP community or keys, by device ID.
	SNMP map[uint32]SNMPSecrets `json:"snmp,omitempty"`
	// TLSPrivateKey is the PEM private key of Data.TLSCertificate.
	TLSPrivateKey string `json:"tls_private_key,omitempty"`
	// PasswordHashes holds each user's password hash, by user ID.
	PasswordHashes map[int64]string `json:"password_hashes"`
	// Reference data credentials, if set.
	MaxMindLicenseKey string `json:"maxmind_license_key,omitempty"`
	IPinfoToken       string `json:"ipinfo_token,omitempty"`
	IP2LocationToken  string `json:"ip2location_token,omitempty"`
}

// SNMPSecrets are a device's SNMP secrets; each is empty if not used.
type SNMPSecrets struct {
	Community string `json:"community,omitempty"`
	AuthKey   string `json:"auth_key,omitempty"`
	PrivKey   string `json:"priv_key,omitempty"`
}

// Summary describes a backup, for the admin to confirm before restoring.
type Summary struct {
	// Version is the backup layout version.
	Version int `json:"version"`
	// EddymeterVersion is the release that wrote the backup.
	EddymeterVersion string    `json:"eddymeter_version"`
	CreatedAt        time.Time `json:"created_at"`
	Users            int       `json:"users"`
	Admins           int       `json:"admins"`
	Devices          int       `json:"devices"`
	Interfaces       int       `json:"interfaces"`
	SNMPDevices      int       `json:"snmp_devices"`
	SubnetLabels     int       `json:"subnet_labels"`
	SavedViews       int       `json:"saved_views"`
	TLSCertificate   bool      `json:"tls_certificate"`
	OrganizationName string    `json:"organization_name"`
	// Warnings are set by Restore for parts of the backup it couldn't
	// apply as they were, such as flow ports this server can't open.
	Warnings []string `json:"warnings,omitempty"`
}

func summarize(h header, d *Data) Summary {
	s := Summary{
		Version:          h.Version,
		EddymeterVersion: h.EddymeterVersion,
		CreatedAt:        h.CreatedAt,
		Users:            len(d.Users),
		Devices:          len(d.Devices),
		SubnetLabels:     len(d.SubnetLabels),
		SavedViews:       len(d.SavedViews),
		TLSCertificate:   d.TLSCertificate != nil,
		OrganizationName: d.Settings.Organization.Name,
	}
	for _, u := range d.Users {
		if u.Role == "admin" {
			s.Admins++
		}
	}
	for _, dev := range d.Devices {
		s.Interfaces += len(dev.Interfaces)
		if dev.SNMP != nil {
			s.SNMPDevices++
		}
	}
	return s
}
