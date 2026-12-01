package setuphelp

import (
	"fmt"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// OpenWrt names of the SNMPv3 protocols that net-snmp 5.9's createUser
// accepts (the snmpd of OpenWrt 24.10 and 25.12). It offers no AES-192 or
// AES-256.
var (
	openWrtAuth = map[snmp.AuthProtocol]string{
		snmp.AuthMD5: "MD5", snmp.AuthSHA: "SHA", snmp.AuthSHA224: "SHA-224",
		snmp.AuthSHA256: "SHA-256", snmp.AuthSHA384: "SHA-384", snmp.AuthSHA512: "SHA-512",
	}
	openWrtPriv = map[snmp.PrivProtocol]string{snmp.PrivDES: "DES", snmp.PrivAES: "AES"}
)

// openWrtSNMPSections are the UCI sections, in /etc/config/snmpd, that the
// SNMP commands write. Setup deletes them all before writing those it
// needs, so switching between SNMPv2c and SNMPv3 leaves nothing behind,
// and Undo deletes them all.
var openWrtSNMPSections = []string{
	"eddymeter", "eddymeter_v2c", "eddymeter_view", "eddymeter_access", "eddymeter_v3",
}

// OpenWrtSNMPScript returns commands for an OpenWrt router's shell that
// install net-snmp's snmpd and let this server read the router, without
// write access.
//
// For SNMPv2c they add a community that only this server's address can
// use, with its own group, view, and access sections. For SNMPv3 they add
// a user with the package's v3 section; snmpd can't limit a user to an
// address, so its keys protect it. SNMPv3 needs the snmpd-ssl package.
// Restrict limits the package's default "public" community, which any
// address can read, to the router itself.
func OpenWrtSNMPScript(opts SNMPOptions) (SNMPScript, error) {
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

	var b strings.Builder
	set := func(name, option, value string) {
		if option == "" {
			fmt.Fprintf(&b, "uci set snmpd.%s=%s\n", name, value)
			return
		}
		fmt.Fprintf(&b, "uci set snmpd.%s.%s=%s\n", name, option, openWrtQuote(value))
	}
	var deletes strings.Builder
	for _, s := range openWrtSNMPSections {
		fmt.Fprintf(&deletes, "uci -q delete snmpd.%s\n", s)
	}

	switch opts.Version {
	case snmp.V2c:
		community := value(opts.Community, PlaceholderCommunity)
		if err := openWrtCheckWord("community", community); err != nil {
			return SNMPScript{}, err
		}
		if strings.EqualFold(community, "public") || strings.EqualFold(community, "private") {
			return SNMPScript{}, &InputError{Message: fmt.Sprintf(
				"%q is a community of OpenWrt's default snmpd configuration; choose another", community)}
		}
		b.WriteString(openWrtInstall("snmpd-nossl", "/usr/sbin/snmpd"))
		b.WriteString(deletes.String())
		com2sec := "com2sec"
		if !addr.Is4() {
			com2sec = "com2sec6"
		}
		set("eddymeter", "", com2sec)
		set("eddymeter", "secname", "eddymeter")
		set("eddymeter", "source", netip.PrefixFrom(addr, addr.BitLen()).String())
		set("eddymeter", "community", community)
		set("eddymeter_v2c", "", "group")
		set("eddymeter_v2c", "group", "eddymeter")
		set("eddymeter_v2c", "version", "v2c")
		set("eddymeter_v2c", "secname", "eddymeter")
		set("eddymeter_view", "", "view")
		set("eddymeter_view", "viewname", "eddymeter")
		set("eddymeter_view", "type", "included")
		set("eddymeter_view", "oid", ".1")
		set("eddymeter_access", "", "access")
		set("eddymeter_access", "group", "eddymeter")
		set("eddymeter_access", "context", "none")
		set("eddymeter_access", "version", "any")
		set("eddymeter_access", "level", "noauth")
		set("eddymeter_access", "prefix", "exact")
		set("eddymeter_access", "read", "eddymeter")
		set("eddymeter_access", "write", "none")
		set("eddymeter_access", "notify", "none")
		set("general", "", "snmpd")
	case snmp.V3:
		user := strings.TrimSpace(opts.Username)
		if user == "" {
			user = DefaultSNMPUser
		}
		if err := openWrtCheckWord("user name", user); err != nil {
			return SNMPScript{}, err
		}
		var auth, authKey, priv, privKey string
		switch opts.SecurityLevel {
		case snmp.NoAuthNoPriv:
		case snmp.AuthNoPriv, snmp.AuthPriv:
			var ok bool
			if auth, ok = openWrtAuth[opts.AuthProtocol]; !ok {
				return SNMPScript{}, &InputError{Message: fmt.Sprintf(
					"OpenWrt's snmpd doesn't support the %s authentication protocol; use SHA-256", opts.AuthProtocol)}
			}
			authKey = value(opts.AuthKey, PlaceholderAuthKey)
			if opts.SecurityLevel == snmp.AuthPriv {
				if priv, ok = openWrtPriv[opts.PrivProtocol]; !ok {
					return SNMPScript{}, &InputError{Message: fmt.Sprintf(
						"OpenWrt's snmpd supports AES and DES privacy only, not %s; use AES", opts.PrivProtocol)}
				}
				privKey = value(opts.PrivKey, PlaceholderPrivKey)
			}
		default:
			return SNMPScript{}, &InputError{Message: "choose a security level"}
		}
		for _, key := range []string{opts.AuthKey, opts.PrivKey} {
			if strings.ContainsFunc(key, unicode.IsControl) || strings.ContainsAny(key, `"\`) {
				return SNMPScript{}, &InputError{Message: `the keys can't contain control characters, double quotes, or backslashes`}
			}
			if key != "" && utf8.RuneCountInString(key) < snmp.MinKeyLength {
				return SNMPScript{}, &InputError{Message: fmt.Sprintf(
					"OpenWrt's snmpd needs keys of at least %d characters", snmp.MinKeyLength)}
			}
		}
		b.WriteString(openWrtInstall("snmpd-ssl", ""))
		b.WriteString(deletes.String())
		set("general", "", "snmpd")
		b.WriteString("[ \"$(uci -q get snmpd.general.snmp_version)\" = v3 ] || uci set snmpd.general.snmp_version='v1/v2c/v3'\n")
		set("eddymeter_v3", "", "v3")
		set("eddymeter_v3", "username", user)
		set("eddymeter_v3", "allow_write", "0")
		if auth != "" {
			set("eddymeter_v3", "auth_type", auth)
			set("eddymeter_v3", "auth_pass", authKey)
		}
		if priv != "" {
			set("eddymeter_v3", "privacy_type", priv)
			set("eddymeter_v3", "privacy_pass", privKey)
		}
	default:
		return SNMPScript{}, &InputError{Message: `the SNMP version must be "v2c" or "v3"`}
	}
	set("general", "enabled", "1")
	b.WriteString("uci commit snmpd\n/etc/init.d/snmpd enable\n/etc/init.d/snmpd restart\n")

	script.Setup = b.String()
	script.Restrict = "uci -q set snmpd.public.source='localhost'\n" +
		"uci -q set snmpd.public6.source='localhost'\n" +
		"uci commit snmpd\n/etc/init.d/snmpd restart\n"
	script.Undo = deletes.String() + "uci commit snmpd\n/etc/init.d/snmpd restart\n"
	script.Verify = "uci show snmpd | grep eddymeter\n" +
		"grep -E '^(com2sec6?|rouser) ' /var/run/snmpd.conf\n"
	return script, nil
}

// openWrtCheckWord checks a community or user name, which OpenWrt's snmpd
// init script writes to snmpd.conf without quotes.
func openWrtCheckWord(what, s string) error {
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) ||
		strings.ContainsAny(s, `"'\`) {
		return &InputError{Message: fmt.Sprintf(
			"the %s can't contain spaces, quotes, backslashes, or control characters on OpenWrt", what)}
	}
	return nil
}
