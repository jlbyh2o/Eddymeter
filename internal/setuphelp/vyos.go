package setuphelp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// VyOS flow-accounting settings the helper uses. They follow the CLI of
// VyOS's rolling release, whose flow accounting is the ipt_NETFLOW kernel
// module; see docs/exporters/vyos.md, which also gives the commands for
// VyOS 1.4 and 1.5.
const (
	// VyOSVersion is the export format: NetFlow version 10, which is IPFIX.
	// VyOS's default is version 9.
	VyOSVersion = "10"
	// VyOSActiveTimeout is the longest a flow is held before it is
	// exported, in seconds. VyOS's default is 1800 (30 minutes), which holds
	// back reports of long connections.
	VyOSActiveTimeout = 60
	// VyOSMinPort is the lowest collector port VyOS accepts.
	VyOSMinPort = 1025
	// VyOSSNMPName names the SNMPv3 group and view the SNMPv3 commands add.
	VyOSSNMPName = "eddymeter"
)

// vyosInterfaces are the interfaces the flow commands capture on. The admin
// replaces them with the router's internal (LAN-side) interfaces; eth1 is
// the LAN on most VyOS installations, with eth0 the WAN.
var vyosInterfaces = []string{"eth1"}

// VyOS is the guide for VyOS routers on the rolling release.
var VyOS = Guide{
	ID:       "vyos",
	Docs:     "exporters/vyos.md",
	Language: "vyos",
	Flow:     VyOSScript,
	SNMP:     VyOSSNMPScript,
}

// vyosConfigure wraps configuration commands so they can be pasted into
// VyOS's operational mode: it enters configuration mode, applies and saves
// the changes, and leaves configuration mode again.
func vyosConfigure(commands string) string {
	return "configure\n" + commands + "commit\nsave\nexit\n"
}

// VyOSScript returns commands for VyOS's rolling release that send IPFIX
// to this server.
//
// They capture on the router's internal interfaces only, in both
// directions: VyOS records a packet entering an interface before routing
// and NAT, so its records have no output interface (65535), and with
// enable-egress also records a packet leaving an interface, after NAT is
// undone, with both interfaces. On the LAN side, uploads are recorded as
// they enter and downloads as they leave, each once and with the internal
// host's address. Eddymeter derives their direction from addresses.
//
// VyOS keeps one collector entry per address, and setting its port
// replaces the old one, so pasting the commands twice, or again with
// another of the collector's ports, never adds a second target. Undo
// deletes only this server's entry.
func VyOSScript(opts FlowOptions) (Script, error) {
	if err := CheckAddress(opts.Addr); err != nil {
		return Script{}, err
	}
	if opts.Port == 0 {
		return Script{}, &InputError{Message: "enter a port from 1 to 65535"}
	}
	if opts.Port < VyOSMinPort {
		return Script{}, &InputError{Message: fmt.Sprintf(
			"VyOS sends flows only to ports %d to 65535; choose another of Eddymeter's ports", VyOSMinPort)}
	}
	addr := opts.Addr.Unmap().String()

	var setup strings.Builder
	for _, iface := range vyosInterfaces {
		fmt.Fprintf(&setup, "set system flow-accounting netflow interface %s\n", iface)
	}
	setup.WriteString("set system flow-accounting enable-egress\n")
	fmt.Fprintf(&setup, "set system flow-accounting netflow version %s\n", VyOSVersion)
	fmt.Fprintf(&setup, "set system flow-accounting netflow active-timeout %d\n", VyOSActiveTimeout)
	fmt.Fprintf(&setup, "set system flow-accounting netflow server %s port %d\n", addr, opts.Port)

	return Script{
		Setup: vyosConfigure(setup.String()),
		Undo:  vyosConfigure(fmt.Sprintf("delete system flow-accounting netflow server %s\n", addr)),
		// The kernel module's statistics are readable without root.
		Verify: "show configuration commands | match flow-accounting\ncat /proc/net/stat/ipt_netflow\n",
	}, nil
}

// VyOS names of the SNMPv3 protocols it supports: VyOS offers
// MD5 and SHA-1 authentication, and DES and AES (128-bit) privacy.
var (
	vyosAuth = map[snmp.AuthProtocol]string{snmp.AuthMD5: "md5", snmp.AuthSHA: "sha"}
	vyosPriv = map[snmp.PrivProtocol]string{snmp.PrivDES: "des", snmp.PrivAES: "aes"}
)

// vyosCommunity is the form of community VyOS accepts.
var vyosCommunity = regexp.MustCompile(`^[A-Za-z0-9_!@*#-]{1,100}$`)

// VyOSSNMPScript returns VyOS commands that let this server read the router
// over SNMP without write access. An SNMP v2c community is restricted to the
// server's address; VyOS can't restrict an SNMPv3 user to an address, and
// requires both authentication and privacy for it.
//
// VyOS requires an SNMPv3 engine ID and hashes the users' keys with it, but
// doesn't make one up, so the SNMPv3 commands set one derived from the
// device ID: the same for every paste on one router, and different for each
// router (see vyosEngineID).
func VyOSSNMPScript(opts SNMPOptions) (SNMPScript, error) {
	if err := CheckAddress(opts.Addr); err != nil {
		return SNMPScript{}, err
	}
	addr := opts.Addr.Unmap()

	var script SNMPScript
	value := func(s, placeholder string) string {
		if s == "" {
			script.Placeholders = true
			return placeholder
		}
		return s
	}
	for _, v := range []string{opts.Community, opts.Username, opts.AuthKey, opts.PrivKey} {
		if strings.ContainsFunc(v, unicode.IsControl) {
			return SNMPScript{}, &InputError{Message: "the community, user name, or keys contain control characters"}
		}
	}

	switch opts.Version {
	case snmp.V2c:
		name := value(opts.Community, PlaceholderCommunity)
		if !vyosCommunity.MatchString(name) {
			return SNMPScript{}, &InputError{Message: "VyOS accepts communities of up to 100 letters, digits, " +
				"and the characters - _ ! @ * #"}
		}
		community := "service snmp community " + vyosQuote(name)
		script.Setup = vyosConfigure("delete " + community + "\n" +
			"set " + community + " authorization ro\n" +
			"set " + community + " network " + fmt.Sprintf("%s/%d", addr, addr.BitLen()) + "\n")
		script.Undo = vyosConfigure("delete " + community + "\n")
	case snmp.V3:
		if opts.SecurityLevel != snmp.AuthPriv {
			return SNMPScript{}, &InputError{Message: "VyOS's SNMPv3 users need both authentication and privacy; " +
				"choose authPriv"}
		}
		auth, ok := vyosAuth[opts.AuthProtocol]
		if !ok {
			return SNMPScript{}, &InputError{Message: fmt.Sprintf(
				"VyOS supports MD5 and SHA authentication only, not %q; use SHA", opts.AuthProtocol)}
		}
		priv, ok := vyosPriv[opts.PrivProtocol]
		if !ok {
			return SNMPScript{}, &InputError{Message: fmt.Sprintf(
				"VyOS supports AES and DES privacy only, not %q; use AES", opts.PrivProtocol)}
		}
		name := strings.TrimSpace(opts.Username)
		if name == "" {
			name = DefaultSNMPUser
		}
		if strings.ContainsAny(name, "()|-") || strings.ContainsFunc(name, unicode.IsSpace) {
			return SNMPScript{}, &InputError{Message: "VyOS user names can't contain spaces or the characters ( ) | -"}
		}
		for _, key := range []string{opts.AuthKey, opts.PrivKey} {
			if key != "" && utf8.RuneCountInString(key) < snmp.MinKeyLength {
				return SNMPScript{}, &InputError{Message: fmt.Sprintf(
					"VyOS needs keys of at least %d characters", snmp.MinKeyLength)}
			}
		}
		user := "service snmp v3 user " + vyosQuote(name)
		group := "service snmp v3 group " + VyOSSNMPName
		view := "service snmp v3 view " + VyOSSNMPName
		script.Setup = vyosConfigure("set service snmp v3 engineid " + vyosQuote(vyosEngineID(opts.DeviceID)) + "\n" +
			"set " + view + " oid 1\n" +
			"set " + group + " mode ro\n" +
			"set " + group + " seclevel priv\n" +
			"set " + group + " view " + VyOSSNMPName + "\n" +
			"delete " + user + "\n" +
			"set " + user + " auth type " + auth + "\n" +
			"set " + user + " auth plaintext-password " + vyosQuote(value(opts.AuthKey, PlaceholderAuthKey)) + "\n" +
			"set " + user + " privacy type " + priv + "\n" +
			"set " + user + " privacy plaintext-password " + vyosQuote(value(opts.PrivKey, PlaceholderPrivKey)) + "\n" +
			"set " + user + " group " + VyOSSNMPName + "\n" +
			"set " + user + " mode ro\n")
		script.Undo = vyosConfigure("delete " + user + "\n" +
			"delete " + group + "\n" +
			"delete " + view + "\n")
	default:
		return SNMPScript{}, &InputError{Message: `the SNMP version must be "v2c" or "v3"`}
	}
	script.Verify = "show configuration commands | match snmp\n"
	return script, nil
}

// vyosQuote returns s as a single-quoted word for VyOS's shell, which is
// bash: nothing inside single quotes is special except the quote itself.
func vyosQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// vyosRandom fills b with random bytes. Tests replace it.
var vyosRandom = func(b []byte) { _, _ = rand.Read(b) } // never fails since Go 1.24

// vyosEngineID returns an SNMPv3 engine ID for the device with the given
// ID, in the form of VyOS's own example (RFC 1910's 12 octets): four zero
// octets of enterprise number, then eight octets of a hash of the device
// ID, as 24 lowercase hex digits. Without a device (ID 0), the eight
// octets are random.
func vyosEngineID(deviceID int64) string {
	id := make([]byte, 12)
	if deviceID == 0 {
		vyosRandom(id[4:])
	} else {
		sum := sha256.Sum256(fmt.Appendf(nil, "eddymeter vyos snmpv3 engine id %d", deviceID))
		copy(id[4:], sum[:])
	}
	return hex.EncodeToString(id)
}
