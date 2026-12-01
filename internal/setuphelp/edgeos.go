package setuphelp

import (
	"fmt"
	"strings"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// EdgeOS flow-accounting settings the helper uses. They come from
// Ubiquiti's documentation for EdgeOS 2.0 and 3.0; see
// docs/exporters/ubiquiti-edgeos.md.
const (
	// EdgeOSVersion is the export format: 10 is IPFIX, which EdgeOS has
	// offered since 1.4.0.
	EdgeOSVersion = "10"
	// EdgeOSMaxActiveLife reports long connections every minute, in
	// seconds, as Ubiquiti's own NetFlow example does.
	EdgeOSMaxActiveLife = 60
)

// EdgeOSInterfaces are the interfaces the setup commands capture flows
// on: the WAN and LAN ports of a basic EdgeRouter setup. The admin
// replaces them with the router's own routed interfaces, as the page and
// the web UI say.
var EdgeOSInterfaces = []string{"eth0", "eth1"}

// edgeOSTimeouts are the flow-accounting timeouts, in seconds, from
// Ubiquiti's NetFlow example: idle flows end after a minute (TCP flows
// ten seconds after a FIN or RST), and long flows are reported every
// minute.
var edgeOSTimeouts = []struct {
	name    string
	seconds int
}{
	{"expiry-interval", 60},
	{"flow-generic", 60},
	{"icmp", 60},
	{"max-active-life", EdgeOSMaxActiveLife},
	{"tcp-fin", 10},
	{"tcp-generic", 60},
	{"tcp-rst", 10},
	{"udp", 60},
}

// EdgeOS is the guide for Ubiquiti EdgeRouters running EdgeOS 2.0 or 3.0.
var EdgeOS = Guide{
	ID:       "edgeos",
	Docs:     "exporters/ubiquiti-edgeos.md",
	Language: "edgeos",
	Flow:     EdgeOSScript,
	SNMP:     EdgeOSSNMPScript,
}

// EdgeOSScript returns EdgeOS commands that send flow accounting (IPFIX)
// to this server. They enter configuration mode, commit, save, and exit.
//
// EdgeOS keeps one entry per collector address, with a single port, so
// setting the server again replaces its port rather than adding a second
// entry: pasting the commands twice, or with another of the collector's
// ports, never makes the router send each flow twice, and other
// collectors' entries are left alone. Flow accounting captures packets as
// they enter each listed interface (ingress only), after destination NAT,
// so each forwarded packet is counted once and port-forwarded traffic shows
// the internal host. Undo removes only this server's entry.
func EdgeOSScript(opts FlowOptions) (Script, error) {
	if err := CheckAddress(opts.Addr); err != nil {
		return Script{}, err
	}
	if opts.Port == 0 {
		return Script{}, &InputError{Message: "enter a port from 1 to 65535"}
	}
	addr := opts.Addr.Unmap().String()

	var setup strings.Builder
	setup.WriteString("configure\n")
	for _, iface := range EdgeOSInterfaces {
		fmt.Fprintf(&setup, "set system flow-accounting interface %s\n", iface)
	}
	setup.WriteString("set system flow-accounting ingress-capture post-dnat\n")
	setup.WriteString("set system flow-accounting disable-memory-table\n")
	fmt.Fprintf(&setup, "set system flow-accounting netflow version %s\n", EdgeOSVersion)
	fmt.Fprintf(&setup, "set system flow-accounting netflow server %s port %d\n", addr, opts.Port)
	for _, t := range edgeOSTimeouts {
		fmt.Fprintf(&setup, "set system flow-accounting netflow timeout %s %d\n", t.name, t.seconds)
	}
	setup.WriteString(edgeOSCommit)

	return Script{
		Setup:  setup.String(),
		Undo:   edgeOSConfigure([]string{"delete system flow-accounting netflow server " + addr}),
		Verify: "configure\nshow system flow-accounting\nexit\n",
	}, nil
}

// edgeOSCommit applies, saves, and leaves configuration mode.
const edgeOSCommit = "commit\nsave\nexit\n"

// EdgeOS names of the SNMPv3 protocols its documentation covers: SHA
// (SHA-1) or MD5 authentication, and AES (128-bit) or DES privacy.
var (
	edgeOSAuth = map[snmp.AuthProtocol]string{snmp.AuthMD5: "md5", snmp.AuthSHA: "sha"}
	edgeOSPriv = map[snmp.PrivProtocol]string{snmp.PrivDES: "des", snmp.PrivAES: "aes"}
)

// EdgeOSSNMPScript returns EdgeOS commands that let this server read the
// router over SNMP without write access. An SNMPv2c community is limited to
// the server's address. EdgeOS can't limit an SNMPv3 user to an address, so
// an SNMPv3 user is protected by its keys alone; its group and view, which
// let it read everything without writing, have the user's name.
//
// Every command is a set, which replaces a value rather than adding one, so
// pasting the commands twice changes nothing. Undo deletes the community, or
// the user and its group and view; SNMP stays on for anything else.
func EdgeOSSNMPScript(opts SNMPOptions) (SNMPScript, error) {
	if err := CheckAddress(opts.Addr); err != nil {
		return SNMPScript{}, err
	}
	addr := opts.Addr.Unmap().String()

	var script SNMPScript
	value := func(s, placeholder string) string {
		if s == "" {
			script.Placeholders = true
			return placeholder
		}
		return s
	}
	name := strings.TrimSpace(opts.Username)
	for _, v := range []string{opts.Community, name, opts.AuthKey, opts.PrivKey} {
		if err := checkEdgeOSValue(v); err != nil {
			return SNMPScript{}, err
		}
	}
	for _, key := range []string{opts.AuthKey, opts.PrivKey} {
		if key != "" && len(key) < snmp.MinKeyLength {
			return SNMPScript{}, &InputError{Message: fmt.Sprintf(
				"SNMPv3 keys must be at least %d characters", snmp.MinKeyLength)}
		}
	}

	var setup, undo []string
	switch opts.Version {
	case snmp.V2c:
		community := value(opts.Community, PlaceholderCommunity)
		if strings.EqualFold(community, "public") {
			return SNMPScript{}, &InputError{Message: `"public" is the community everyone tries first; choose another name`}
		}
		c := "service snmp community " + edgeOSQuote(community)
		setup = []string{
			"set " + c + " authorization ro",
			"set " + c + " client " + addr,
		}
		undo = []string{"delete " + c}
	case snmp.V3:
		if name == "" {
			name = DefaultSNMPUser
		}
		var seclevel string
		switch opts.SecurityLevel {
		case snmp.AuthNoPriv:
			seclevel = "auth"
		case snmp.AuthPriv:
			seclevel = "priv"
		case snmp.NoAuthNoPriv:
			return SNMPScript{}, &InputError{Message: "EdgeOS SNMPv3 users authenticate; choose authNoPriv or authPriv"}
		default:
			return SNMPScript{}, &InputError{Message: "choose a security level"}
		}
		auth, ok := edgeOSAuth[opts.AuthProtocol]
		if !ok {
			return SNMPScript{}, &InputError{Message: fmt.Sprintf(
				"EdgeOS's documentation covers SHA and MD5 authentication, not %s; use SHA", opts.AuthProtocol)}
		}
		quoted := edgeOSQuote(name)
		user := "service snmp v3 user " + quoted
		group := "service snmp v3 group " + quoted
		view := "service snmp v3 view " + quoted
		setup = []string{
			"set " + view + " oid 1",
			"set " + group + " view " + quoted,
			"set " + group + " mode ro",
			"set " + group + " seclevel " + seclevel,
			"set " + user + " auth type " + auth,
			"set " + user + " auth plaintext-key " + edgeOSQuote(value(opts.AuthKey, PlaceholderAuthKey)),
		}
		if opts.SecurityLevel == snmp.AuthPriv {
			priv, ok := edgeOSPriv[opts.PrivProtocol]
			if !ok {
				return SNMPScript{}, &InputError{Message: fmt.Sprintf(
					"EdgeOS's documentation covers AES and DES privacy, not %s; use AES", opts.PrivProtocol)}
			}
			setup = append(setup,
				"set "+user+" privacy type "+priv,
				"set "+user+" privacy plaintext-key "+edgeOSQuote(value(opts.PrivKey, PlaceholderPrivKey)))
		}
		setup = append(setup, "set "+user+" group "+quoted, "set "+user+" mode ro")
		undo = []string{"delete " + user, "delete " + group, "delete " + view}
	default:
		return SNMPScript{}, &InputError{Message: `the SNMP version must be "v2c" or "v3"`}
	}

	script.Setup = edgeOSConfigure(setup)
	script.Undo = edgeOSConfigure(undo)
	script.Verify = "configure\nshow service snmp\nexit\n"
	return script, nil
}

// edgeOSConfigure wraps configuration commands in configure, commit, save,
// and exit.
func edgeOSConfigure(commands []string) string {
	return "configure\n" + strings.Join(commands, "\n") + "\n" + edgeOSCommit
}

// checkEdgeOSValue rejects a community, user name, or key that the EdgeOS
// shell or its configuration file can't hold safely: EdgeOS doesn't
// document how it stores quotes, backslashes, or spaces, so the helper
// accepts printable ASCII without them.
func checkEdgeOSValue(s string) error {
	for _, r := range s {
		if r <= ' ' || r > '~' || strings.ContainsRune(`'"\`, r) {
			return &InputError{Message: `the community, user name, and keys may use printable ASCII characters other than spaces, quotes, and backslashes`}
		}
	}
	if len(s) > snmp.MaxSecretLength {
		return &InputError{Message: fmt.Sprintf("the community, user name, and keys must be at most %d characters", snmp.MaxSecretLength)}
	}
	return nil
}

// edgeOSQuote returns s quoted for the EdgeOS shell (bash), in which single
// quotes keep every other character as it is. checkEdgeOSValue has already
// rejected single quotes.
func edgeOSQuote(s string) string { return "'" + s + "'" }
