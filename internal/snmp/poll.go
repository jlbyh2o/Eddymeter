package snmp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gosnmp/gosnmp"
)

// Target is a device to poll.
type Target struct {
	Addr netip.Addr
	Port uint16
	Credentials
}

// PollOptions bound one poll.
type PollOptions struct {
	// Timeout is how long to wait for each response; Retries is how many
	// times to resend a request that got none.
	Timeout time.Duration
	Retries int
}

// Default PollOptions values: a request is tried three times, two seconds
// each, so an unreachable device fails within about six seconds.
const (
	DefaultTimeout = 2 * time.Second
	DefaultRetries = 2
)

// PollFunc polls a device for its interfaces and system description. Poll
// is the real one; tests substitute their own.
type PollFunc func(ctx context.Context, t Target, opts PollOptions) (Result, error)

// MaxInterfaces bounds the interfaces one poll accepts, to keep a confused
// device from filling the database.
const MaxInterfaces = 10_000

// Lengths SNMP strings are cut to, in characters. Names longer than an
// interface name can be (internal/interfaces) are cut to fit.
const (
	maxNameLength        = 64
	maxDescriptionLength = 255
	// maxSysDescrLength is sysDescr's own limit (SNMPv2-MIB).
	maxSysDescrLength = 255
	// maxObjectIDLength bounds a sysObjectID in characters; real ones are
	// a few dozen.
	maxObjectIDLength = 255
)

// maxRepetitions is the number of rows each GETBULK request asks for: few
// enough that a response fits a 1,500-byte packet on most devices.
const maxRepetitions = 20

// IF-MIB columns that are walked.
const (
	oidIfDescr     = ".1.3.6.1.2.1.2.2.1.2"
	oidIfSpeed     = ".1.3.6.1.2.1.2.2.1.5"
	oidIfName      = ".1.3.6.1.2.1.31.1.1.1.1"
	oidIfHighSpeed = ".1.3.6.1.2.1.31.1.1.1.15"
	oidIfAlias     = ".1.3.6.1.2.1.31.1.1.1.18"
)

// SNMPv2-MIB system group objects read with one GET.
const (
	oidSysDescr    = ".1.3.6.1.2.1.1.1.0"
	oidSysObjectID = ".1.3.6.1.2.1.1.2.0"
)

// ifSpeedMax is the ifSpeed value meaning "faster than ifSpeed can
// represent; see ifHighSpeed".
const ifSpeedMax = 4_294_967_295

// PollError is a failed poll, with a message meant for users.
type PollError struct {
	Message string
	Err     error
}

func (e *PollError) Error() string { return e.Message }
func (e *PollError) Unwrap() error { return e.Err }

// Poll walks a device's interface table over SNMP and returns its
// interfaces, ordered by ifIndex, and reads its sysObjectID and sysDescr
// with one more request. Errors are *PollError, with a message that says
// what to check; a device that doesn't answer for sysObjectID and sysDescr
// still polls successfully, with an empty System.
func Poll(ctx context.Context, t Target, opts PollOptions) (Result, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.Retries < 0 {
		opts.Retries = 0
	}
	client, err := newClient(ctx, t, opts)
	if err != nil {
		return Result{}, err
	}
	if err := client.Connect(); err != nil {
		return Result{}, &PollError{Message: fmt.Sprintf("can't reach %s: %v", hostPort(t), err), Err: err}
	}
	defer func() { _ = client.Conn.Close() }()

	rows := map[uint32]*row{}
	for _, oid := range []string{oidIfName, oidIfDescr, oidIfAlias, oidIfHighSpeed, oidIfSpeed} {
		if err := walk(client, oid, rows); err != nil {
			return Result{}, describe(ctx, t, opts, err)
		}
	}
	if len(rows) == 0 {
		return Result{}, &PollError{Message: "the device answered but reported no interfaces; " +
			"check that its SNMP access includes the interface table (IF-MIB)"}
	}
	return Result{System: readSystem(client), Interfaces: interfacesFrom(rows)}, nil
}

// readSystem reads sysObjectID.0 and sysDescr.0. Detecting the vendor is
// only a hint, so a device that doesn't answer, or answers with something
// else, gets an empty System rather than a failed poll.
func readSystem(client *gosnmp.GoSNMP) System {
	// One try: the device has answered the walks, so a lost response
	// isn't worth delaying the poll for.
	client.Retries = 0
	pkt, err := client.Get([]string{oidSysObjectID, oidSysDescr})
	if err != nil || pkt == nil || pkt.Error != gosnmp.NoError {
		return System{}
	}
	var s System
	for _, pdu := range pkt.Variables {
		switch pdu.Name {
		case oidSysObjectID:
			if v, ok := pdu.Value.(string); ok && pdu.Type == gosnmp.ObjectIdentifier {
				s.ObjectID = normalOID(v)
			}
		case oidSysDescr:
			s.Descr = text(pdu, maxSysDescrLength)
		}
	}
	return s
}

// normalOID returns an OID in dotted form without a leading dot, or "" if
// it isn't one.
func normalOID(oid string) string {
	oid = strings.TrimPrefix(oid, ".")
	if oid == "" || len(oid) > maxObjectIDLength {
		return ""
	}
	for arc := range strings.SplitSeq(oid, ".") {
		if arc == "" || strings.ContainsFunc(arc, func(r rune) bool { return r < '0' || r > '9' }) {
			return ""
		}
	}
	return oid
}

func newClient(ctx context.Context, t Target, opts PollOptions) (*gosnmp.GoSNMP, error) {
	client := &gosnmp.GoSNMP{
		Target:         t.Addr.Unmap().String(),
		Port:           t.Port,
		Transport:      "udp",
		Context:        ctx,
		Timeout:        opts.Timeout,
		Retries:        opts.Retries,
		MaxRepetitions: maxRepetitions,
	}
	if client.Port == 0 {
		client.Port = DefaultPort
	}
	switch t.Version {
	case V2c:
		client.Version = gosnmp.Version2c
		client.Community = t.Community
		return client, nil
	case V3:
	default:
		return nil, &PollError{Message: fmt.Sprintf("unsupported SNMP version %q", t.Version)}
	}

	client.Version = gosnmp.Version3
	client.SecurityModel = gosnmp.UserSecurityModel
	usm := &gosnmp.UsmSecurityParameters{
		UserName:               t.Username,
		AuthenticationProtocol: gosnmp.NoAuth,
		PrivacyProtocol:        gosnmp.NoPriv,
	}
	switch t.SecurityLevel {
	case NoAuthNoPriv:
		client.MsgFlags = gosnmp.NoAuthNoPriv
	case AuthNoPriv, AuthPriv:
		client.MsgFlags = gosnmp.AuthNoPriv
		usm.AuthenticationProtocol = authProtocols[t.AuthProtocol]
		usm.AuthenticationPassphrase = t.AuthKey
		if t.SecurityLevel == AuthPriv {
			client.MsgFlags = gosnmp.AuthPriv
			usm.PrivacyProtocol = privProtocols[t.PrivProtocol]
			usm.PrivacyPassphrase = t.PrivKey
		}
	default:
		return nil, &PollError{Message: fmt.Sprintf("unsupported security level %q", t.SecurityLevel)}
	}
	if usm.AuthenticationProtocol == 0 || usm.PrivacyProtocol == 0 {
		return nil, &PollError{Message: "unsupported authentication or privacy protocol"}
	}
	client.SecurityParameters = usm
	return client, nil
}

var authProtocols = map[AuthProtocol]gosnmp.SnmpV3AuthProtocol{
	AuthMD5: gosnmp.MD5, AuthSHA: gosnmp.SHA, AuthSHA224: gosnmp.SHA224,
	AuthSHA256: gosnmp.SHA256, AuthSHA384: gosnmp.SHA384, AuthSHA512: gosnmp.SHA512,
}

var privProtocols = map[PrivProtocol]gosnmp.SnmpV3PrivProtocol{
	PrivDES: gosnmp.DES, PrivAES: gosnmp.AES, PrivAES192: gosnmp.AES192, PrivAES256: gosnmp.AES256,
	PrivAES192C: gosnmp.AES192C, PrivAES256C: gosnmp.AES256C,
}

// row collects one interface's columns.
type row struct {
	name, descr, alias string
	highSpeed, speed   uint64
	hasHigh            bool
}

// errTooMany stops a walk of a device with more than MaxInterfaces.
var errTooMany = errors.New("too many interfaces")

func walk(client *gosnmp.GoSNMP, column string, rows map[uint32]*row) error {
	prefix := column + "."
	return client.BulkWalk(column, func(pdu gosnmp.SnmpPDU) error {
		idx, err := strconv.ParseUint(strings.TrimPrefix(pdu.Name, prefix), 10, 32)
		if !strings.HasPrefix(pdu.Name, prefix) || err != nil || idx == 0 {
			return nil // not an ifIndex row
		}
		r, ok := rows[uint32(idx)]
		if !ok {
			if len(rows) >= MaxInterfaces {
				return errTooMany
			}
			r = &row{}
			rows[uint32(idx)] = r
		}
		switch column {
		case oidIfName:
			r.name = text(pdu, maxNameLength)
		case oidIfDescr:
			r.descr = text(pdu, maxNameLength)
		case oidIfAlias:
			r.alias = text(pdu, maxDescriptionLength)
		case oidIfHighSpeed:
			r.highSpeed, r.hasHigh = number(pdu)
		case oidIfSpeed:
			r.speed, _ = number(pdu)
		}
		return nil
	})
}

// text returns an OCTET STRING value as clean text: valid UTF-8, with
// control characters turned into spaces, trimmed, and at most maxLen
// characters.
func text(pdu gosnmp.SnmpPDU, maxLen int) string {
	b, ok := pdu.Value.([]byte)
	if pdu.Type != gosnmp.OctetString || !ok {
		return ""
	}
	s := strings.ToValidUTF8(string(b), "�")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxLen {
		s = strings.TrimSpace(string([]rune(s)[:maxLen]))
	}
	return s
}

func number(pdu gosnmp.SnmpPDU) (uint64, bool) {
	switch pdu.Type {
	case gosnmp.Gauge32, gosnmp.Counter32, gosnmp.Integer, gosnmp.Uinteger32, gosnmp.Counter64:
	default:
		return 0, false
	}
	n := gosnmp.ToBigInt(pdu.Value)
	if n.Sign() < 0 || !n.IsUint64() {
		return 0, false
	}
	return n.Uint64(), true
}

var megabit = big.NewInt(1_000_000)

func interfacesFrom(rows map[uint32]*row) []Interface {
	out := make([]Interface, 0, len(rows))
	for idx, r := range rows {
		in := Interface{IfIndex: idx, Name: r.name, Description: r.alias}
		if in.Name == "" {
			in.Name = r.descr
		}
		// ifHighSpeed is in megabits per second; ifSpeed, in bits, tops out
		// at about 4.3 Gb/s.
		switch {
		case r.hasHigh && r.highSpeed > 0:
			bps := new(big.Int).Mul(new(big.Int).SetUint64(r.highSpeed), megabit)
			if bps.IsUint64() {
				in.Speed = bps.Uint64()
			}
		case r.speed != ifSpeedMax:
			in.Speed = r.speed
		}
		out = append(out, in)
	}
	slices.SortFunc(out, func(a, b Interface) int { return cmp.Compare(a.IfIndex, b.IfIndex) })
	return out
}

func hostPort(t Target) string {
	port := t.Port
	if port == 0 {
		port = DefaultPort
	}
	return netip.AddrPortFrom(t.Addr.Unmap(), port).String()
}

// describe turns an error from gosnmp into a PollError that says what to
// check.
func describe(ctx context.Context, t Target, opts PollOptions, err error) error {
	where := hostPort(t)
	msg := ""
	switch {
	case errors.Is(err, errTooMany):
		msg = fmt.Sprintf("the device reports more than %d interfaces", MaxInterfaces)
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		msg = "the poll was canceled or took too long"
	case errors.Is(err, gosnmp.ErrUnknownUsername):
		msg = fmt.Sprintf("the device doesn't know the SNMPv3 user %q", t.Username)
	case errors.Is(err, gosnmp.ErrWrongDigest):
		msg = "authentication failed: check the authentication protocol and key"
	case errors.Is(err, gosnmp.ErrDecryption):
		msg = "the device couldn't decrypt the request: check the privacy protocol and key"
	case errors.Is(err, gosnmp.ErrUnknownSecurityLevel):
		msg = "the device doesn't allow this security level for this user"
	case errors.Is(err, gosnmp.ErrNotInTimeWindow):
		msg = "the device rejected the request as outside its time window; try again"
	case strings.Contains(err.Error(), "not authentic"):
		// Devices report a wrong user, key, or protocol without
		// authenticating the report, which gosnmp discards as not authentic.
		msg = "the device rejected the SNMPv3 credentials: check the user name, security level, " +
			"and the authentication and privacy protocols and keys"
	case errors.Is(err, syscall.ECONNREFUSED):
		msg = fmt.Sprintf("%s refused the request: nothing answers SNMP on UDP port %d there. "+
			"If the device answers SNMP on another of its addresses, enter that address", t.Addr.Unmap(), t.Port)
	case errors.Is(err, gosnmp.ErrMaxRetriesExceeded), isTimeout(err):
		tries := opts.Retries + 1
		msg = fmt.Sprintf("no response from %s after %d %s of %s each. Check the address and port, "+
			"and that SNMP is enabled on the device and allows requests from this server",
			where, tries, plural(tries, "try", "tries"), opts.Timeout)
		if t.Version == V2c {
			msg += ". Devices don't answer a wrong community at all, so check the community too"
		}
	default:
		msg = fmt.Sprintf("SNMP request to %s failed: %v", where, err)
	}
	return &PollError{Message: msg, Err: err}
}

func isTimeout(err error) bool {
	var te interface{ Timeout() bool }
	return errors.As(err, &te) && te.Timeout()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
