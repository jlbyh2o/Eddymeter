import type { ScriptGuide } from "../types";

/** VyOS rolling release: flow accounting (IPFIX), with commands from internal/setuphelp/vyos.go. */
export const vyos: ScriptGuide = {
  id: "vyos",
  label: "VyOS",
  group: "router",
  vendorHint: "VyOS",
  protocols: ["IPFIX"],
  defaultPort: 2055,
  summary:
    "Commands that send the router's flow accounting (IPFIX) from its LAN interfaces to Eddymeter. For the VyOS rolling release; the docs page has commands for VyOS 1.4 and 1.5.",
  kind: "script",
  script: "vyos",
  terminal:
    "the router's shell (SSH or console) in operational mode, after changing eth1 to its LAN interfaces",
  check:
    "The first command should list your LAN interfaces, `enable-egress`, and a `netflow server` with this server's address and port. The second shows the exporter's statistics: `Protocol version 10`, `Timeouts: active 60s`, and a `sock` line with this server's address and port.",
  undo: "Stops sending flows to this server and leaves other collectors alone. If this server is the only collector, VyOS refuses the commit; run `delete system flow-accounting`, `commit`, `save`, and `exit` instead.",
  notes: [
    "These commands are for VyOS's rolling release; VyOS 1.4 and 1.5 reject them. The docs page has the commands for 1.4 and 1.5.",
    "**Before pasting, change `eth1`** to every internal interface with hosts on it: each LAN port, bridge (`br0`), and VLAN (`eth1.10`), one `netflow interface` line each. **Never list the WAN** (such as `eth0` or `pppoe0`): VyOS records traffic entering it before NAT, with the router's public address instead of the internal host's, so downloads would count twice.",
    "Once the router is approved, set **Direction from** to **Addresses** on its **Interfaces** tab: traffic VyOS records as it enters an interface has output interface 65535, so Eddymeter tells inbound from outbound by whether addresses are internal. Never mark interface 65535 **Ignore**: that would drop every upload.",
    "`enable-egress` records traffic as it leaves the listed interfaces, after NAT is undone: downloads are recorded leaving the LAN, uploads entering it, each once and with the internal host's address. Traffic between two listed interfaces, such as between VLANs, is recorded on both and counts twice.",
    "`active-timeout 60` reports long connections every minute. VyOS's default is 30 minutes, so a large download would show up late and all at once.",
    "VyOS keeps one entry per collector address, so pasting the commands again, or with another port, replaces the port instead of adding a second target. VyOS accepts ports from 1025 to 65535.",
    "VyOS sends templates often, so the router shows up on the Devices page, waiting for approval, within seconds of its first traffic. Its flows are stored once an admin approves it.",
  ],
  snmp: [
    "Optional: once the router is approved, open it on the Devices page and fill in **SNMP**. Eddymeter then writes VyOS commands that turn on read-only SNMP. Use SNMPv3 with SHA and AES (VyOS requires the authPriv level), or SNMP v2c, which the commands restrict to this server's address.",
  ],
  snmpScript: {
    setup:
      "Paste these into the router's shell in operational mode. The first `delete` reports that there's nothing to delete the first time; pasting the commands again with the same community or user name replaces it (a different name adds a second one; remove the old one with the undo commands). VyOS requires an SNMPv3 engine ID, so the SNMPv3 commands set one derived from this device, the same every time. If the router already has one, leave out the `engineid` line: changing it invalidates other SNMPv3 users' keys.",
    undo: "Stops Eddymeter from reading the router. If nothing else uses SNMP, also run `delete service snmp` in configuration mode.",
  },
  docs: "exporters/vyos",
  // Ingress records carry output interface 65535 (0 on VyOS 1.4 and 1.5).
  directionFrom: "addresses",
  verification: { status: "vm", versions: "VyOS rolling 2026.12.01" },
};
