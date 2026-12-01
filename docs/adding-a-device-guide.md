# Adding a device guide

A **device guide** tells people how to point one kind of router, firewall, or
switch at Eddymeter. It appears in two places:

- in the web UI, under **Devices → Add a device** and on a device's
  **SNMP & setup** tab, with this server's address and flow port filled in;
- on the documentation site, as a page under **Devices and exporters**.

Each guide is a few small files, so a pull request that adds one touches only
its own files plus one line in each index. This page walks through them,
using the MikroTik RouterOS guide as the worked example. Read
[CONTRIBUTING.md](https://github.com/jlbyh2o/Eddymeter/blob/master/CONTRIBUTING.md)
first for the development setup and sign-off rules.

## Before you start

- **Work from the vendor's documentation.** Every setting in your guide must
  come from the vendor's own manuals, CLI reference, or knowledge base, or
  from your own device. Note the URL and the firmware version each source
  covers; the docs page must cite them. Don't copy configuration or text
  from other flow analyzers' documentation or source code.
- **Pick the protocol.** Prefer IPFIX, then NetFlow v9, then NetFlow v5.
  Use sFlow v5 for switches that only sample. Eddymeter decodes all four on
  every port.
- **Pick the kind of guide:**
  - a **script guide** if the device has a command line (RouterOS, EdgeOS,
    VyOS, OpenWrt, FortiOS, IOS-XE, and so on). Eddymeter writes the
    commands on the server, in Go, with golden-file tests;
  - a **steps guide** if setup happens in a web interface (OPNsense,
    pfSense, and so on). It is plain data in the web UI.

## The files

| File | Script guide | Steps guide |
|---|---|---|
| `docs/exporters/<vendor-os>.md` — the docs page | yes | yes |
| `site/sidebars.ts` and `docs/README.md` — one line each for the page | yes | yes |
| `web/src/lib/device-guides/guides/<id>.ts` — the registry entry | yes | yes |
| `web/src/lib/device-guides/guides/index.ts` — one line | yes | yes |
| `internal/setuphelp/<id>.go` — the script generator | yes | no |
| `internal/setuphelp/guides.go` — one line in `guides` | yes | no |
| `internal/setuphelp/testdata/<id>-*.golden` — generated, then reviewed | yes | no |
| `internal/snmp/vendors.go` — the vendor's row, for detection over SNMP | yes | yes |
| `internal/snmp/vendors_test.go` — one entry in `webOnlyGuides` | no | yes |
| `internal/decode/testdata/captures/<id>-<protocol>.pcap` — only if a public capture exists | optional | optional |

`<id>` is a short name in lowercase letters, digits, and hyphens: the vendor,
plus the OS where a vendor has several, such as `mikrotik`, `edgeos`,
`opnsense`, or `cisco-ios-xe`.

## 1. The docs page

Add `docs/exporters/<vendor-os>.md`, and list it in `site/sidebars.ts` under
**Devices and exporters** and in `docs/README.md`.
[MikroTik RouterOS](exporters/mikrotik-routeros.md) is the model. Every page
needs these sections:

1. **Setup**: the commands or menu steps, using the documentation address
   `192.0.2.2` and port `2055`, and why each setting is chosen (timeouts,
   which interfaces, which direction).
2. **Check**: how to see on the device that export is on, and what to expect
   in Eddymeter (the device appears under **Waiting for approval**).
3. **Undo**: how to stop sending flows to Eddymeter without disturbing other
   collectors.
4. **SNMP**: how to turn on read-only SNMP for Eddymeter's address only, how
   to check it, and how to remove it. If the device can't do SNMP, say so.
5. **Sources**: the vendor documentation you used, as links, with the
   firmware versions they cover, and the guide's status: tested on
   hardware, tested in a virtual machine (with the version), or based on
   vendor documentation and untested.

For a script guide, the page must show exactly the commands the generator
writes for `192.0.2.2`, port `2055`, and a collector listening on `2055`,
`4739`, and `6343`, in code blocks whose language is the guide's `Language`
(`routeros` for MikroTik), and the SNMPv2c commands for `192.0.2.2` with the
placeholder community. A test fails if they differ, so the page and the web
UI never disagree.

## 2. The script generator (script guides only)

Add `internal/setuphelp/<id>.go` with a `Guide` and its functions.
`internal/setuphelp/mikrotik.go` and `mikrotik_snmp.go` are the example:

```go
// MikroTik is the guide for MikroTik RouterOS v7 routers.
var MikroTik = Guide{
	ID:       "mikrotik",
	Docs:     "exporters/mikrotik-routeros.md",
	Language: "routeros",
	Flow:     MikroTikScript,
	SNMP:     MikroTikSNMPScript, // nil if the guide has no SNMP commands
}
```

`Flow` takes `FlowOptions` (this server's address, the port to send to, and
every port the collector listens on) and returns a `Script`: `Setup`,
`Undo`, and `Verify` commands. `SNMP` takes the address, SNMP credentials,
and the ID of the device the commands are for (0 if none), and returns an
`SNMPScript`. Then add one line to `guides` in
`internal/setuphelp/guides.go`, keeping it sorted by ID:

```go
var guides = []Guide{
	MikroTik,
	// YourGuide,
}
```

Rules for the commands:

- **Safe to paste twice.** Pasting the setup commands again, or again with
  another of Eddymeter's ports, must not make the device send each flow
  twice. MikroTik's setup first removes any target that points at this
  address on one of the collector's ports, then adds one. If the device's
  CLI replaces a setting rather than adding to a list (such as VyOS's
  `set`), that's safe already.
- **Leave other collectors alone.** Undo removes only what setup added.
- **Check the input.** Call `CheckAddress` on the address, reject port 0,
  and return an `*InputError` with a message for the user. Quote anything
  the user typed (such as an SNMP community) for the device's shell, and
  reject control characters, as `mikrotik_snmp.go` does.
- **SNMP is read-only and restricted** to Eddymeter's address. Unentered
  secrets become placeholders such as `PlaceholderCommunity`. If the device
  grants SNMP access by default once SNMP is on, put the commands that lock
  that down in `Restrict`.

Then generate the golden files and **read every one** before committing:

```sh
go test ./internal/setuphelp -update
git diff --stat internal/setuphelp/testdata
go test ./internal/setuphelp
```

The tests in `internal/setuphelp/guides_test.go` run for every guide in
`guides`: golden files for four flow cases and five SNMP cases (a guide that
rejects an SNMP case, for example because the device lacks a protocol,
records the error), bad input, the docs page, and a match with the web
registry. You don't need to write test code for a new guide, but add tests
for behavior specific to your device, as `mikrotik_snmp_test.go` does.

The API serves every guide at `GET /api/exporter-setup/scripts/<id>` and
`POST /api/exporter-setup/scripts/<id>/snmp` without further changes.

## 3. The registry entry

Add `web/src/lib/device-guides/guides/<id>.ts`, and one line to
`web/src/lib/device-guides/guides/index.ts`, keeping it sorted:

```ts
export { mikrotik } from "./mikrotik";
```

The fields are described in `web/src/lib/device-guides/types.ts`. The
MikroTik entry, `guides/mikrotik.ts`, looks like this (shortened):

```ts
export const mikrotik: ScriptGuide = {
  id: "mikrotik",
  label: "MikroTik RouterOS",
  group: "router", // "router" (routers and firewalls), "switch", or "generic"
  vendorHint: "MikroTik", // what a device is marked with to show this guide
  protocols: ["IPFIX"],
  defaultPort: 2055, // the device's own default collector port
  summary: "Commands that send the router's Traffic Flow (IPFIX) to Eddymeter. Needs RouterOS 7.",
  kind: "script",
  script: "mikrotik", // the Guide ID in internal/setuphelp
  terminal: "the router's terminal (WinBox, WebFig, or SSH)",
  check: "Traffic Flow should show enabled=yes, and the target list this server's address and port.",
  undo: "Stops sending flows to this server. ...",
  notes: ["`active-flow-timeout=1m` reports long connections every minute. ..."],
  snmp: ["Optional: once the router is approved, open it on the Devices page and fill in **SNMP**. ..."],
  snmpScript: { setup: "...", restrict: "...", undo: "..." }, // only if the Go guide has SNMP
  docs: "exporters/mikrotik-routeros",
  verification: { status: "hardware", versions: "RouterOS 7" },
};
```

A steps guide has `kind: "steps"` and lists `setup`, `check`, and `undo`
steps instead of `script`, `terminal`, and the descriptions. Each step is one
line of text and may use `` `code` ``, `**bold**`, and the placeholders
`{address}` and `{port}`, which the web UI fills in; see
`guides/netflow.ts`.

Set `verification` honestly:

| `status` | Badge | When |
|---|---|---|
| `"vendor-docs"` | Based on vendor documentation for *versions*, untested | You wrote it from documentation and didn't run it on a device. `versions` names the firmware versions the documentation covers, such as `"EdgeOS 2.0"`. |
| `"vm"` | Tested in a virtual machine (*version*) | You followed it on a virtual machine of a software router and saw flows and SNMP interface names arrive. |
| `"hardware"` | Tested on hardware (*versions*) | You followed it on a real device. |

If the device's records don't carry interfaces that tell outbound from
inbound, set `directionFrom: "addresses"`. That's the case for an exporter
that captures on one interface and reports it as both the input and the
output interface (softflowd on OpenWrt), or that reports no output
interface (0 on VyOS 1.4 and 1.5, 65535 on the VyOS rolling release) for
traffic it records as it enters. A device of that type that still
derives direction from interface roles then gets a suggestion on its
**Interfaces** tab, with a one-click switch for admins, to derive direction
from addresses (see
[Counting each conversation once](architecture.md#counting-each-conversation-once)).
Say so in the guide's steps and docs page too. Leave the field out when
interface roles work.

New guides start as `"vendor-docs"` unless you tested them. The badge links
to the **Device guide problem** issue form, which is how reports from real
devices come in; a guide moves up a level when someone confirms it works.

`pnpm --dir web test` checks every registry entry: unique IDs and vendor
hints, required fields, an existing docs page, and a verification status for
every device guide.

## 4. Vendor detection

When a device has SNMP set up, Eddymeter reads its `sysObjectID` and
`sysDescr` and, if the device has no type yet, suggests the guide for its
vendor (see [SNMP polling](snmp.md#detecting-the-devices-vendor)). The
mapping is one table, `vendors` in `internal/snmp/vendors.go`. Each row has
a `sysObjectID` prefix below `1.3.6.1.4.1`, starting with the vendor's
enterprise number from IANA's
[Private Enterprise Numbers](https://www.iana.org/assignments/enterprise-numbers/)
registry, an optional regular expression that `sysDescr` must match, the
vendor's name, and the guide ID:

```go
{"14988", `(?i)\bSwOS\b`, Vendor{"MikroTik SwOS", ""}},
{"14988", "", Vendor{"MikroTik RouterOS", "mikrotik"}},
```

Rows with a pattern are tried before rows without, and longer prefixes
before shorter ones, so a vendor with several operating systems has a row
with a pattern for each and one without for the rest. If the vendor already
has a row without a guide, set its guide rather than adding a row.

Use the `sysObjectID` and `sysDescr` your device reports (`snmpget -v2c -c
<community> <address> 1.3.6.1.2.1.1.2.0 1.3.6.1.2.1.1.1.0`), or the vendor's
MIB documentation. A device whose agent is a general-purpose one, such as
net-snmp on Linux or FreeBSD (enterprise `8072`), reports that agent's
enterprise; match it only with a `sysDescr` pattern that names your device,
and don't map plain Linux or FreeBSD to your guide.

The tests in `internal/snmp/vendors_test.go` fail if a device guide has no
row, or a row names a guide that doesn't exist. Add cases for your device to
`TestDetectVendor`. A steps guide also adds its ID to `webOnlyGuides` in that
file. If your devices can't be told apart over SNMP, list the guide in
`notDetected` there instead, and say why in the pull request.

## 5. A capture fixture, if one exists

If the vendor, or another project, publishes a sample capture of this
device's exports under a license that allows redistribution under terms
compatible with Apache-2.0, add it as
`internal/decode/testdata/captures/<id>-<protocol>.pcap` and list it, with
its source and license, in that directory's README. `TestCaptureFixtures`
decodes every capture there. Say in the pull request if you found none.

Never commit a capture of your own network: it holds your real addresses.

## 6. Before opening the pull request

```sh
mise run lint
go test ./internal/setuphelp ./internal/snmp ./internal/decode
pnpm --dir web test
mise run docs:build
```

In the pull request, list the vendor documentation you used and say whether
you tested the guide, and on what. Open the dialog at **Devices → Add a
device**, pick your device type, and check that the commands or steps read
well with a long IPv6 address and with the dialog at its narrowest.
