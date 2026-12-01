// Package snmp polls devices over SNMP for the names, descriptions, and
// speeds of their interfaces. SNMP is optional: it only improves the names
// that interfaces discovered from flows are shown with.
//
// Each device can have SNMP settings: SNMP v2c with a community, or SNMPv3
// with a user and optional authentication and privacy. The community and
// the v3 keys are encrypted in the database (see internal/secrets) and never
// returned by the API.
//
// The Service polls every enabled, approved device periodically, a few at a
// time, walking ifName, ifDescr, ifAlias, ifHighSpeed, and ifSpeed from
// IF-MIB, and hands what it found to the interface service, which stores
// it. Names an admin gave interfaces always win over SNMP names, and roles
// an admin set are never changed.
package snmp

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Version is an SNMP version.
type Version string

// SNMP versions.
const (
	V2c Version = "v2c"
	V3  Version = "v3"
)

// SecurityLevel is an SNMPv3 security level.
type SecurityLevel string

// SNMPv3 security levels.
const (
	NoAuthNoPriv SecurityLevel = "noAuthNoPriv"
	AuthNoPriv   SecurityLevel = "authNoPriv"
	AuthPriv     SecurityLevel = "authPriv"
)

// AuthProtocol is an SNMPv3 authentication protocol.
type AuthProtocol string

// SNMPv3 authentication protocols. MD5 is obsolete and offered only for old
// devices.
const (
	AuthMD5    AuthProtocol = "MD5"
	AuthSHA    AuthProtocol = "SHA"
	AuthSHA224 AuthProtocol = "SHA-224"
	AuthSHA256 AuthProtocol = "SHA-256"
	AuthSHA384 AuthProtocol = "SHA-384"
	AuthSHA512 AuthProtocol = "SHA-512"
)

// AuthProtocols lists the authentication protocols, strongest last.
var AuthProtocols = []AuthProtocol{AuthMD5, AuthSHA, AuthSHA224, AuthSHA256, AuthSHA384, AuthSHA512}

// PrivProtocol is an SNMPv3 privacy (encryption) protocol.
type PrivProtocol string

// SNMPv3 privacy protocols. DES is obsolete and offered only for old
// devices. AES-192 and AES-256 come in two variants that localize keys
// differently: the plain ones follow the draft by Blumenthal et al. (as in
// Net-SNMP), the "-C" ones the draft by Reeder et al. (as on Cisco devices).
const (
	PrivDES     PrivProtocol = "DES"
	PrivAES     PrivProtocol = "AES"
	PrivAES192  PrivProtocol = "AES-192"
	PrivAES256  PrivProtocol = "AES-256"
	PrivAES192C PrivProtocol = "AES-192-C"
	PrivAES256C PrivProtocol = "AES-256-C"
)

// PrivProtocols lists the privacy protocols.
var PrivProtocols = []PrivProtocol{PrivDES, PrivAES, PrivAES192, PrivAES256, PrivAES192C, PrivAES256C}

// DefaultPort is the standard SNMP port.
const DefaultPort uint16 = 161

// Limits on settings.
const (
	// MinKeyLength is the shortest SNMPv3 authentication or privacy
	// passphrase (RFC 3414 requires at least 8 characters).
	MinKeyLength = 8
	// MaxSecretLength bounds communities, user names, and passphrases.
	MaxSecretLength = 128
)

// Credentials say how to authenticate to a device.
type Credentials struct {
	Version Version
	// Community is the SNMP v2c community.
	Community string
	// The rest are for SNMPv3. Protocols and keys are empty when the
	// security level doesn't use them.
	SecurityLevel SecurityLevel
	Username      string
	AuthProtocol  AuthProtocol
	AuthKey       string
	PrivProtocol  PrivProtocol
	PrivKey       string
}

// Settings are a device's SNMP settings.
type Settings struct {
	// Enabled turns periodic polling on.
	Enabled bool
	// Port is the device's SNMP port, normally DefaultPort.
	Port uint16
	// Target is the address to poll. The zero Addr means the device's
	// exporter address.
	Target netip.Addr
	Credentials
}

// Status is the outcome of a device's latest poll.
type Status struct {
	// LastPoll is when the latest poll finished; zero if it hasn't been
	// polled since its settings were saved.
	LastPoll time.Time
	// LastSuccess is when a poll last succeeded.
	LastSuccess time.Time
	// LastError explains why the latest poll failed; "" if it succeeded.
	LastError string
	// Interfaces is how many interfaces the latest successful poll found.
	Interfaces int
	// System is what the device last said about itself. A failed poll, or
	// one that couldn't read it, keeps the previous value.
	System System
}

// System is what a device's SNMP agent says about itself, from the
// SNMPv2-MIB system group.
type System struct {
	// ObjectID is sysObjectID.0 in dotted form without a leading dot, such
	// as "1.3.6.1.4.1.14988.1". Its enterprise number, the arc after
	// 1.3.6.1.4.1, names the vendor (see DetectVendor).
	ObjectID string
	// Descr is sysDescr.0, a line of text that usually names the product,
	// operating system, and version.
	Descr string
}

// Vendor returns the vendor the device's ObjectID and Descr name, if any
// row of the vendor table matches them.
func (s System) Vendor() (Vendor, bool) { return DetectVendor(s.ObjectID, s.Descr) }

// Result is what one poll read from a device.
type Result struct {
	// System is empty if the device didn't answer for the system group;
	// it is never a reason for a poll to fail.
	System     System
	Interfaces []Interface
}

// Interface is what a poll found about one interface.
type Interface struct {
	IfIndex uint32
	// Name is the ifName, or the ifDescr if the device has no ifName.
	Name string
	// Description is the ifAlias.
	Description string
	// Speed is in bits per second; 0 means unknown.
	Speed uint64
}

// Errors returned by the Service.
var (
	// ErrNotConfigured is returned for a device without SNMP settings.
	ErrNotConfigured = errors.New("SNMP is not set up for this device")
	// ErrNoDevice is returned by Store.Save for a device that doesn't exist.
	ErrNoDevice = errors.New("device not found")
)

// ValidationError reports invalid settings. Its message is meant for users.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// Normalize trims the settings, drops values their version or security
// level doesn't use, and checks them.
func (s Settings) Normalize() (Settings, error) {
	if s.Port == 0 {
		s.Port = DefaultPort
	}
	if s.Target.IsValid() {
		s.Target = s.Target.Unmap().WithZone("")
		if s.Target.IsUnspecified() || s.Target.IsMulticast() {
			return Settings{}, invalid("the SNMP address must be a unicast address")
		}
	}
	c, err := s.normalize()
	if err != nil {
		return Settings{}, err
	}
	s.Credentials = c
	return s, nil
}

func (c Credentials) normalize() (Credentials, error) {
	switch c.Version {
	case V2c:
		if err := checkSecret("community", c.Community, 1); err != nil {
			return Credentials{}, err
		}
		return Credentials{Version: V2c, Community: c.Community}, nil
	case V3:
	default:
		return Credentials{}, invalid(`the SNMP version must be "v2c" or "v3"`)
	}

	out := Credentials{Version: V3, SecurityLevel: c.SecurityLevel, Username: strings.TrimSpace(c.Username)}
	if err := checkSecret("user name", out.Username, 1); err != nil {
		return Credentials{}, err
	}
	switch c.SecurityLevel {
	case NoAuthNoPriv:
		return out, nil
	case AuthNoPriv, AuthPriv:
	default:
		return Credentials{}, invalid(`the security level must be "noAuthNoPriv", "authNoPriv", or "authPriv"`)
	}

	if !slices.Contains(AuthProtocols, c.AuthProtocol) {
		return Credentials{}, invalid("choose an authentication protocol")
	}
	if err := checkSecret("authentication key", c.AuthKey, MinKeyLength); err != nil {
		return Credentials{}, err
	}
	out.AuthProtocol, out.AuthKey = c.AuthProtocol, c.AuthKey
	if c.SecurityLevel == AuthNoPriv {
		return out, nil
	}

	if !slices.Contains(PrivProtocols, c.PrivProtocol) {
		return Credentials{}, invalid("choose a privacy protocol")
	}
	if err := checkSecret("privacy key", c.PrivKey, MinKeyLength); err != nil {
		return Credentials{}, err
	}
	out.PrivProtocol, out.PrivKey = c.PrivProtocol, c.PrivKey
	return out, nil
}

// checkSecret checks a community, user name, or key: it must be valid UTF-8
// without control characters, and from minLen to MaxSecretLength
// characters long.
func checkSecret(what, s string, minLen int) error {
	n := utf8.RuneCountInString(s)
	switch {
	case s == "":
		return invalid("enter the %s", what)
	case !utf8.ValidString(s):
		return invalid("the %s is not valid UTF-8", what)
	case strings.ContainsFunc(s, unicode.IsControl):
		return invalid("the %s contains control characters", what)
	case n < minLen:
		return invalid("the %s must be at least %d characters", what, minLen)
	case n > MaxSecretLength:
		return invalid("the %s must be at most %d characters", what, MaxSecretLength)
	}
	return nil
}
