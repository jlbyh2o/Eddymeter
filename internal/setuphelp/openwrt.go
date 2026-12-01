package setuphelp

import (
	"fmt"
	"net/netip"
	"strings"
)

// OpenWrt softflowd settings the helper uses. They follow the softflowd
// package of OpenWrt 24.10 and 25.12 (softflowd 1.1.0); see
// docs/exporters/openwrt.md.
const (
	// OpenWrtSection names the UCI section, in /etc/config/softflowd, of
	// the softflowd instance that sends flows to Eddymeter. Setup replaces
	// the whole section, so pasting it twice still leaves one instance.
	OpenWrtSection = "eddymeter"
	// OpenWrtExportVersion is softflowd's -v value: 10 is IPFIX.
	OpenWrtExportVersion = "10"
	// OpenWrtTimeout is softflowd's -t value. softflowd expires a flow
	// once it has lasted maxlife seconds, so long connections are reported
	// every minute instead of when they go idle or end.
	OpenWrtTimeout = "maxlife=60"
	// OpenWrtLANInterface is the OpenWrt network interface whose device
	// softflowd captures on, and OpenWrtLANDevice the device to use if it
	// isn't up: the LAN bridge of OpenWrt's default configuration.
	OpenWrtLANInterface = "lan"
	OpenWrtLANDevice    = "br-lan"
)

// OpenWrt is the guide for OpenWrt routers, which export flows with the
// softflowd package.
var OpenWrt = Guide{
	ID:       "openwrt",
	Docs:     "exporters/openwrt.md",
	Language: "sh",
	Flow:     OpenWrtScript,
	SNMP:     OpenWrtSNMPScript,
}

// openWrtInstall returns commands that install an OpenWrt package with apk
// (OpenWrt 25.12 and later) or opkg (24.10 and earlier). If binary is set,
// they install the package only if binary doesn't exist yet.
func openWrtInstall(pkg, binary string) string {
	install := "$pkg update && $pkg $add " + pkg
	if binary != "" {
		install = "[ -x " + binary + " ] || { " + install + "; }"
	}
	return "if command -v apk >/dev/null; then pkg=apk; add=add; else pkg=opkg; add=install; fi\n" +
		install + "\n"
}

// OpenWrtScript returns commands for an OpenWrt router's shell that install
// softflowd and send IPFIX to this server.
//
// The commands keep Eddymeter's settings in their own softflowd instance,
// the UCI section softflowd.eddymeter, which Setup deletes and writes again.
// Pasting Setup twice, or with another port, so still leaves one instance
// with one target, and softflowd instances for other collectors are left
// alone. Because Setup replaces the section rather than looking for
// targets, it doesn't need the collector's other ports.
//
// softflowd captures on the LAN's device (br-lan by default), where
// connections appear once and with their LAN addresses, before NAT. It
// reports every flow with the device's interface index as both its input
// and output interface, so the index matches what SNMP reports for the
// device.
func OpenWrtScript(opts FlowOptions) (Script, error) {
	if err := CheckAddress(opts.Addr); err != nil {
		return Script{}, err
	}
	if opts.Port == 0 {
		return Script{}, &InputError{Message: "enter a port from 1 to 65535"}
	}
	target := netip.AddrPortFrom(opts.Addr.Unmap(), opts.Port).String()
	section := "softflowd." + OpenWrtSection
	set := func(b *strings.Builder, option, value string) {
		fmt.Fprintf(b, "uci set %s.%s=%s\n", section, option, value)
	}

	var setup strings.Builder
	setup.WriteString(openWrtInstall("softflowd", "/usr/sbin/softflowd"))
	setup.WriteString(". /lib/functions/network.sh\n")
	fmt.Fprintf(&setup, "network_get_device lan_dev %s; lan_dev=${lan_dev:-%s}\n", OpenWrtLANInterface, OpenWrtLANDevice)
	setup.WriteString("[ -d /sys/class/net/$lan_dev ] || echo \"No LAN device $lan_dev: set softflowd.eddymeter.interface by hand\"\n")
	fmt.Fprintf(&setup, "uci -q delete %s\n", section)
	fmt.Fprintf(&setup, "uci set %s=softflowd\n", section)
	set(&setup, "enabled", "'1'")
	set(&setup, "interface", `"$(cat /sys/class/net/$lan_dev/ifindex):$lan_dev"`)
	set(&setup, "host_port", openWrtQuote(target))
	set(&setup, "export_version", openWrtQuote(OpenWrtExportVersion))
	set(&setup, "timeout", openWrtQuote(OpenWrtTimeout))
	set(&setup, "pid_file", openWrtQuote("/var/run/softflowd-"+OpenWrtSection+".pid"))
	set(&setup, "control_socket", openWrtQuote(openWrtControlSocket))
	setup.WriteString("uci commit softflowd\n")
	setup.WriteString("/etc/init.d/softflowd enable\n")
	setup.WriteString("/etc/init.d/softflowd restart\n")

	undo := fmt.Sprintf("uci -q delete %s\n", section) +
		"uci commit softflowd\n" +
		"/etc/init.d/softflowd restart\n"

	verify := fmt.Sprintf("uci show %s\n", section) +
		fmt.Sprintf("softflowctl -c %s statistics\n", openWrtControlSocket) +
		"uci show firewall | grep \"offloading='1'\"\n"

	return Script{Setup: setup.String(), Undo: undo, Verify: verify}, nil
}

// openWrtControlSocket is the control socket of Eddymeter's softflowd
// instance, apart from the package's default so that instances don't
// share one.
const openWrtControlSocket = "/var/run/softflowd-" + OpenWrtSection + ".ctl"

// openWrtQuote returns s as a single-quoted string for OpenWrt's shell
// (BusyBox ash).
func openWrtQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
