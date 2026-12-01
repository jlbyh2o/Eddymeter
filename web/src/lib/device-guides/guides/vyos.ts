import type { ScriptGuide } from "../types";

/** VyOS 1.4 and 1.5: flow accounting (IPFIX), with commands from internal/setuphelp/vyos.go. */
export const vyos: ScriptGuide = {
  id: "vyos",
  label: "VyOS",
  group: "router",
  vendorHint: "VyOS",
  protocols: ["IPFIX"],
  defaultPort: 2055,
  summary:
    "Commands that send the router's flow accounting (IPFIX) to Eddymeter. For VyOS 1.4 and 1.5.",
  kind: "script",
  script: "vyos",
  terminal:
    "the router's shell (SSH or console) in operational mode, after changing eth0 and eth1 to the interfaces that carry your traffic (WAN and LAN)",
  check:
    "The output should list your interfaces, `enable-egress`, and a `netflow server` with this server's address and port.",
  undo: "Stops sending flows to this server and leaves other collectors alone. If this server is the only collector, VyOS refuses the commit; run `delete system flow-accounting`, `commit`, `save`, and `exit` instead.",
  notes: [
    'VyOS has no "all interfaces" setting: list every interface traffic passes through, such as `eth0` or `pppoe0` for the WAN and `eth1`, `br0`, or `eth1.10` for LANs. Traffic leaving an interface that isn\'t listed is missing.',
    "`enable-egress` gives each forwarded packet a record with both its interfaces, which Eddymeter needs for the inbound, outbound, and internal directions. VyOS also keeps a record where the packet entered, with no output interface; Eddymeter counts those under the Router direction, so use the Internet, Outbound, Inbound, or Internal directions in reports.",
    "`disable-imt` turns off VyOS's in-memory flow table, which VyOS's documentation says to disable in production because it can overload the CPU.",
    "`max-active-life 60` reports long connections every minute. VyOS's default is a week, so a large download shows up late and all at once.",
    "VyOS keeps one entry per collector address, so pasting the commands again, or with another port, replaces the port instead of adding a second target. VyOS accepts ports from 1025 to 65535.",
    "Within a minute, the router shows up on the Devices page waiting for approval. Its flows are stored once an admin approves it.",
  ],
  snmp: [
    "Optional: once the router is approved, open it on the Devices page and fill in **SNMP**. Eddymeter then writes VyOS commands that turn on read-only SNMP. Use SNMPv3 with SHA and AES (VyOS requires the authPriv level), or SNMP v2c, which the commands restrict to this server's address.",
  ],
  snmpScript: {
    setup:
      "Paste these into the router's shell in operational mode. The first `delete` reports that there's nothing to delete the first time; pasting the commands again with the same community or user name replaces it (a different name adds a second one; remove the old one with the undo commands). SNMPv3 commands set VyOS's example engine ID; leave that line out if the router already has one, as changing it invalidates other SNMPv3 users' keys.",
    undo: "Stops Eddymeter from reading the router. If nothing else uses SNMP, also run `delete service snmp` in configuration mode.",
  },
  docs: "exporters/vyos",
  verification: { status: "vendor-docs", versions: "VyOS 1.4 and 1.5" },
};
