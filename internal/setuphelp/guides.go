package setuphelp

import (
	"net/netip"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// A Guide writes ready-to-paste commands for one device type whose setup
// is a command-line script, such as MikroTik RouterOS. Device types that
// are set up in a web interface have no Guide; the web UI describes them
// with steps alone.
//
// Each guide lives in its own file (mikrotik.go is the worked example) and
// is listed in guides, below. The tests in guides_test.go then check every
// guide against golden files in testdata and against its docs page.
type Guide struct {
	// ID names the device type in the API, as in
	// /api/exporter-setup/scripts/{id}, and in the web UI's guide registry
	// (web/src/lib/device-guides). It is lowercase letters, digits, and
	// hyphens, such as "mikrotik" or "cisco-ios-xe".
	ID string
	// Docs is the guide's page, relative to docs/, such as
	// "exporters/mikrotik-routeros.md".
	Docs string
	// Language is the language name of the page's code blocks, as written
	// after their opening backticks (MikroTik's is RouterOS, in lowercase).
	// The page must show, in blocks of this language, the
	// commands Flow writes for the documentation address 192.0.2.2 on port
	// 2055 with the collector listening on 2055, 4739, and 6343, and the
	// SNMPv2c commands SNMP writes for 192.0.2.2 without a community.
	Language string
	// Flow returns commands that send flows to this server. Setup must be
	// safe to paste twice: pasting it again must not make the device send
	// each flow twice.
	Flow func(FlowOptions) (Script, error)
	// SNMP returns commands that let this server read the device over
	// SNMP, read-only. It is nil if the guide has no SNMP commands.
	SNMP func(SNMPOptions) (SNMPScript, error)
}

// guides lists the device types that have a script generator, one per
// line, sorted by ID. Adding a guide adds one line here.
var guides = []Guide{
	EdgeOS,
	MikroTik,
	OpenWrt,
	VyOS,
}

// LookupGuide returns the guide with the given ID.
func LookupGuide(id string) (Guide, bool) {
	for _, g := range guides {
		if g.ID == id {
			return g, true
		}
	}
	return Guide{}, false
}

// Guides returns every guide, sorted by ID.
func Guides() []Guide {
	out := make([]Guide, len(guides))
	copy(out, guides)
	return out
}

// FlowOptions configures a guide's Flow commands.
type FlowOptions struct {
	// Addr is this server's address, as the device reaches it.
	Addr netip.Addr
	// Port is the UDP port the device sends to.
	Port uint16
	// ListenPorts are all the ports the collector listens on. A script that
	// can find existing targets should replace those that point at Addr on
	// any of them, so the device never sends Eddymeter the same flows
	// twice. Port is always included.
	ListenPorts []uint16
}

// Script is a set of commands to paste into a device's terminal.
type Script struct {
	// Setup sends flows to this server. Pasting it again doesn't add a
	// second target.
	Setup string
	// Undo stops sending flows to this server, and leaves the device's
	// other flow targets alone.
	Undo string
	// Verify shows the settings, so the admin can check them.
	Verify string
}

// SNMPOptions configures a guide's SNMP commands. Its credentials use the
// names of internal/snmp. Empty secrets are written as placeholders, such
// as PlaceholderCommunity, and set SNMPScript.Placeholders.
type SNMPOptions struct {
	// Addr is this server's address, as the device sees it: the only
	// address the device should answer SNMP requests from.
	Addr netip.Addr
	// DeviceID is the Eddymeter device the commands are for, or 0 if they
	// aren't for a known device. Guides that need a value unique to each
	// device, such as VyOS's SNMPv3 engine ID, derive it from this, so the
	// same device always gets the same commands.
	DeviceID int64
	snmp.Credentials
}

// SNMPScript is a set of commands that enable read-only SNMP.
type SNMPScript struct {
	// Setup adds a read-only community (for SNMPv3, a user) that only this
	// server's address can use, and turns SNMP on. Pasting it again
	// replaces the community rather than adding a second one.
	Setup string
	// Restrict locks down access the device grants by default once SNMP is
	// on, such as RouterOS's "public" community. It is empty if the device
	// has no such default.
	Restrict string
	// Undo removes the community. SNMP stays on for other communities.
	Undo string
	// Verify prints the SNMP settings and communities.
	Verify string
	// Placeholders is true if the commands contain a placeholder for a
	// community or key that wasn't entered.
	Placeholders bool
}
