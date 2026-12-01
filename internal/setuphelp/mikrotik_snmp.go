package setuphelp

import (
	"fmt"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jlbyh2o/Flowalyzer/internal/snmp"
)

// Placeholders the MikroTik SNMP commands use for values the admin hasn't
// entered, so the commands can be shown before every value is known.
const (
	PlaceholderCommunity = "CHANGE-ME-COMMUNITY"
	PlaceholderAuthKey   = "CHANGE-ME-AUTH-KEY"
	PlaceholderPrivKey   = "CHANGE-ME-PRIVACY-KEY"
	// DefaultSNMPUser is the SNMPv3 user name suggested when none is
	// entered.
	DefaultSNMPUser = "flowalyzer"
)

// MikroTikSNMPOptions configures MikroTikSNMPScript. Its credentials use
// the names of internal/snmp. Empty secrets are written as placeholders.
type MikroTikSNMPOptions struct {
	// Addr is this server's address, as the router sees it: the only
	// address the router answers SNMP requests from.
	Addr netip.Addr
	snmp.Credentials
}

// SNMPScript is a set of RouterOS commands that enable read-only SNMP.
type SNMPScript struct {
	// Setup adds a read-only community (for SNMPv3, a user) that only this
	// server's address can use, and turns SNMP on. Pasting it again
	// replaces the community rather than adding a second one.
	Setup string
	// Restrict limits RouterOS's default community (named "public" unless
	// renamed; selected by its default flag, so a renamed one is found too)
	// to the router itself and turns off its write access. Turning SNMP on
	// otherwise lets any address read the router with it.
	Restrict string
	// Undo removes the community. SNMP stays on for other communities.
	Undo string
	// Verify prints the SNMP settings and communities.
	Verify string
	// Placeholders is true if the commands contain a placeholder for a
	// community or key that wasn't entered.
	Placeholders bool
}

// RouterOS names of the SNMPv3 protocols it supports. RouterOS v7 also
// offers AES256, but which key localization it uses is not documented, so
// the helper offers only AES (128-bit) and DES.
var (
	routerOSAuth = map[snmp.AuthProtocol]string{
		snmp.AuthMD5: "MD5", snmp.AuthSHA: "SHA1", snmp.AuthSHA256: "SHA256",
		snmp.AuthSHA384: "SHA384", snmp.AuthSHA512: "SHA512",
	}
	routerOSPriv = map[snmp.PrivProtocol]string{snmp.PrivDES: "DES", snmp.PrivAES: "AES"}
)

// MikroTikSNMPScript returns RouterOS v7 commands that let this server read
// the router over SNMP, with a community (or SNMPv3 user) restricted to the
// server's address and without write access.
func MikroTikSNMPScript(opts MikroTikSNMPOptions) (SNMPScript, error) {
	if err := CheckAddress(opts.Addr); err != nil {
		return SNMPScript{}, err
	}
	addr := opts.Addr.Unmap()
	prefix := netip.PrefixFrom(addr, addr.BitLen()).String()

	var script SNMPScript
	value := func(s, placeholder string) string {
		if s == "" {
			script.Placeholders = true
			return placeholder
		}
		return s
	}

	var name string
	var security []string
	switch opts.Version {
	case snmp.V2c:
		name = value(opts.Community, PlaceholderCommunity)
		security = []string{"security=none"}
	case snmp.V3:
		name = strings.TrimSpace(opts.Username)
		if name == "" {
			name = DefaultSNMPUser
		}
		switch opts.SecurityLevel {
		case snmp.NoAuthNoPriv:
			security = []string{"security=none"}
		case snmp.AuthNoPriv, snmp.AuthPriv:
			auth, ok := routerOSAuth[opts.AuthProtocol]
			if !ok {
				return SNMPScript{}, &InputError{Message: fmt.Sprintf(
					"RouterOS doesn't support the %s authentication protocol; use SHA-256", opts.AuthProtocol)}
			}
			security = []string{"security=authorized", "authentication-protocol=" + auth,
				"authentication-password=" + quote(value(opts.AuthKey, PlaceholderAuthKey))}
			if opts.SecurityLevel == snmp.AuthPriv {
				priv, ok := routerOSPriv[opts.PrivProtocol]
				if !ok {
					return SNMPScript{}, &InputError{Message: fmt.Sprintf(
						"the helper writes RouterOS commands for AES and DES only, not %s; use AES", opts.PrivProtocol)}
				}
				security[0] = "security=private"
				security = append(security, "encryption-protocol="+priv,
					"encryption-password="+quote(value(opts.PrivKey, PlaceholderPrivKey)))
			}
		default:
			return SNMPScript{}, &InputError{Message: "choose a security level"}
		}
	default:
		return SNMPScript{}, &InputError{Message: `the SNMP version must be "v2c" or "v3"`}
	}
	if strings.EqualFold(name, "public") {
		return SNMPScript{}, &InputError{Message: `"public" is RouterOS's default community; choose another name`}
	}
	for _, v := range []string{name, opts.AuthKey, opts.PrivKey} {
		if strings.ContainsFunc(v, unicode.IsControl) {
			return SNMPScript{}, &InputError{Message: "the community, user name, or keys contain control characters"}
		}
	}
	for _, key := range []string{opts.AuthKey, opts.PrivKey} {
		if key != "" && utf8.RuneCountInString(key) < snmp.MinKeyLength {
			return SNMPScript{}, &InputError{Message: fmt.Sprintf(
				"RouterOS needs keys of at least %d characters", snmp.MinKeyLength)}
		}
	}

	remove := fmt.Sprintf("/snmp community remove [find name=%s]\n", quote(name))
	script.Setup = remove +
		fmt.Sprintf("/snmp community add name=%s addresses=%s %s read-access=yes write-access=no\n",
			quote(name), prefix, strings.Join(security, " ")) +
		"/snmp set enabled=yes\n"
	script.Restrict = "/snmp community set [find default=yes] addresses=127.0.0.1/32 write-access=no\n"
	script.Undo = remove
	script.Verify = "/snmp print\n/snmp community print\n"
	return script, nil
}

// quote returns s as a RouterOS string literal.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if strings.ContainsRune(`"\$?`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}
