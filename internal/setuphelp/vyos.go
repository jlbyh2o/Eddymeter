package setuphelp

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// VyOS flow-accounting settings the helper uses. They follow the VyOS 1.4
// and 1.5 documentation and CLI definitions; see docs/exporters/vyos.md.
const (
	// VyOSVersion is the export format: NetFlow version 10, which is IPFIX.
	// VyOS's default is version 9.
	VyOSVersion = "10"
	// VyOSMaxActiveLife is the longest a flow is held before it is
	// exported, in seconds. VyOS's default is 604800 (a week), which holds
	// back reports of long connections.
	VyOSMaxActiveLife = 60
	// VyOSMinPort is the lowest collector port VyOS accepts.
	VyOSMinPort = 1025
	// VyOSEngineID is the SNMPv3 engine ID the SNMPv3 commands set. VyOS
	// localizes SNMPv3 keys with the configured engine ID, so one must be
	// set; this is the value from VyOS's own SNMPv3 example.
	VyOSEngineID = "000000000000000000000002"
	// VyOSSNMPName names the SNMPv3 group and view the SNMPv3 commands add.
	VyOSSNMPName = "eddymeter"
)

// vyosInterfaces are the interfaces the flow commands watch. The admin
// replaces them with the router's own WAN and LAN interfaces; eth0 and
// eth1 are the first two Ethernet ports on most VyOS installations.
var vyosInterfaces = []string{"eth0", "eth1"}

// VyOS is the guide for VyOS 1.4 and 1.5 routers.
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

// VyOSScript returns VyOS 1.4 and 1.5 commands that send IPFIX to this
// server.
//
// VyOS keeps one collector entry per address, and setting its port
// replaces the old one, so pasting the commands twice, or again with
// another of the collector's ports, never adds a second target. Flow
// accounting watches ingress traffic on the listed interfaces at the
// start of the router's packet path, before routing, so those records have
// no output interface. Egress accounting adds a record of each forwarded
// packet with both interfaces, which Eddymeter needs to tell inbound from
// outbound; see the docs page for how the two kinds of records count.
// Undo deletes only this server's entry.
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
		fmt.Fprintf(&setup, "set system flow-accounting interface %s\n", iface)
	}
	setup.WriteString("set system flow-accounting enable-egress\n")
	setup.WriteString("set system flow-accounting disable-imt\n")
	fmt.Fprintf(&setup, "set system flow-accounting netflow version %s\n", VyOSVersion)
	fmt.Fprintf(&setup, "set system flow-accounting netflow timeout max-active-life %d\n", VyOSMaxActiveLife)
	fmt.Fprintf(&setup, "set system flow-accounting netflow server %s port %d\n", addr, opts.Port)

	return Script{
		Setup:  vyosConfigure(setup.String()),
		Undo:   vyosConfigure(fmt.Sprintf("delete system flow-accounting netflow server %s\n", addr)),
		Verify: "show configuration commands | match flow-accounting\n",
	}, nil
}

// VyOS names of the SNMPv3 protocols it supports: VyOS 1.4 and 1.5 offer
// MD5 and SHA-1 authentication, and DES and AES (128-bit) privacy.
var (
	vyosAuth = map[snmp.AuthProtocol]string{snmp.AuthMD5: "md5", snmp.AuthSHA: "sha"}
	vyosPriv = map[snmp.PrivProtocol]string{snmp.PrivDES: "des", snmp.PrivAES: "aes"}
)

// vyosCommunity is the form of community VyOS accepts.
var vyosCommunity = regexp.MustCompile(`^[A-Za-z0-9_!@*#-]{1,100}$`)

// VyOSSNMPScript returns VyOS 1.4 and 1.5 commands that let this server read
// the router over SNMP without write access. An SNMP v2c community is
// restricted to the server's address; VyOS can't restrict an SNMPv3 user to
// an address, and requires both authentication and privacy for it.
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
		script.Setup = vyosConfigure("set service snmp v3 engineid " + vyosQuote(VyOSEngineID) + "\n" +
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
