import type { ScriptGuide } from "../types";

/** Ubiquiti EdgeRouter (EdgeOS 2.0 and 3.0): flow accounting (IPFIX), with commands from internal/setuphelp/edgeos.go. */
export const edgeos: ScriptGuide = {
  id: "edgeos",
  label: "Ubiquiti EdgeRouter (EdgeOS)",
  group: "router",
  vendorHint: "EdgeOS",
  protocols: ["IPFIX"],
  defaultPort: 2055,
  summary:
    "Commands that send the router's flow accounting (IPFIX) to Eddymeter. For EdgeOS 2.0 and 3.0; flow accounting turns off hardware offload.",
  kind: "script",
  script: "edgeos",
  terminal:
    "an SSH session to the router (or the CLI in its web interface), after changing eth0 and eth1 to its own interfaces",
  check:
    "The output should list the router's interfaces, `ingress-capture post-dnat`, and a `netflow` section with `version 10` and this server's address and port.",
  undo: "Deletes only this server's collector entry; the version, timeouts, and interfaces stay. If Eddymeter was the only collector, run `delete system flow-accounting` in configuration mode instead (then `commit` and `save`): it turns flow accounting off and lets hardware offload work again.",
  notes: [
    "**Before pasting, change `eth0` and `eth1`** to every interface that routes traffic: the WAN (`pppoe0` for PPPoE, not the Ethernet port under it), each LAN port, `switch0` on an EdgeRouter X, and each VLAN such as `eth1.10`. Use one `interface` line per interface.",
    "Once the router is approved, set **Direction from** to **Addresses** on its **Interfaces** tab: EdgeOS records packets as they enter the router, before routing, so its records have no usable output interface, and Eddymeter tells inbound from outbound by whether addresses are internal. Interface roles other than **Ignore** then don't matter.",
    "EdgeOS captures flows as packets enter the listed interfaces, after destination NAT, so each forwarded packet is counted once and port-forwarded traffic shows the internal host. Don't turn on `enable-egress`: it reports every packet a second time.",
    "**Flow accounting turns off hardware offload**, so the router routes in software and may not reach your internet speed. Ubiquiti's example: an EdgeRouter Lite routes about 300 Mbps without offload and 950 Mbps with it.",
    "The timeouts report long connections every minute. The version, timeouts, and interfaces apply to every collector the router sends to: if another collector needs NetFlow v9, change `version 10` to `version 9`, which Eddymeter reads too.",
    "Use this server's IPv4 address: Ubiquiti doesn't document IPv6 collector addresses.",
    "EdgeOS keeps one port per collector address, so pasting the commands again, or with another port, replaces the port rather than adding a second entry. Other collectors are left alone.",
    "EdgeOS exports IPv4 traffic only, and reconnecting a PPPoE or VPN interface gives it a new interface number.",
    "Within a minute, the router shows up on the Devices page waiting for approval. Its flows are stored once an admin approves it.",
  ],
  snmp: [
    "Optional: once the router is approved, open it on the Devices page and fill in **SNMP**. Eddymeter then writes EdgeOS commands that turn on read-only SNMP.",
    "SNMP v2c is the dependable choice on EdgeOS: its community answers only this server's IPv4 address. SNMPv3 can't be limited to an address, and on EdgeOS 2.0.8 and later its settings may be lost at reboot.",
  ],
  snmpScript: {
    setup:
      "Paste these into the router's CLI. A v2c community is read-only and answers only this server's address; an SNMPv3 user is read-only and needs SHA or MD5 authentication. Pasting them again changes nothing. After an SNMPv3 setup, reboot once and check that the user is still there.",
    undo: "Stops Eddymeter from reading the router. If nothing else uses SNMP, also run `delete service snmp` in configuration mode, then `commit` and `save`.",
  },
  docs: "exporters/ubiquiti-edgeos",
  // Ingress-only capture: records have no usable output interface.
  directionFrom: "addresses",
  verification: { status: "vendor-docs", versions: "EdgeOS 2.0 and 3.0" },
};
