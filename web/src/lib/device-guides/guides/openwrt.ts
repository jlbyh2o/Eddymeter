import type { ScriptGuide } from "../types";

/** OpenWrt 24.10 and 25.12: softflowd (IPFIX), with commands from internal/setuphelp/openwrt.go. */
export const openwrt: ScriptGuide = {
  id: "openwrt",
  label: "OpenWrt",
  group: "router",
  vendorHint: "OpenWrt",
  protocols: ["IPFIX"],
  // softflowd has no default collector port; use Eddymeter's usual one.
  defaultPort: 2055,
  summary:
    "Commands that install softflowd and send the LAN's flows to Eddymeter as IPFIX. For OpenWrt 24.10 and 25.12.",
  kind: "script",
  script: "openwrt",
  terminal: "the router's shell (log in with SSH)",
  check:
    "The eddymeter section should show this server's address and port in host_port, and softflowctl's flow counts should grow. The last command prints nothing unless flow offloading is on.",
  undo: "Deletes Eddymeter's softflowd instance. Other softflowd instances keep running, and the softflowd package stays installed.",
  notes: [
    "Once the router is approved, set **Direction from** to **Addresses** on its **Interfaces** tab: softflowd reports the device it captures on as both input and output, so Eddymeter tells inbound from outbound by whether addresses are internal. Interface roles other than **Ignore** then don't matter.",
    "softflowd captures on the LAN device only (br-lan by default), where each connection appears once with the LAN host's own address, before NAT. Capturing on the WAN device too would count every internet connection twice.",
    "Public addresses on the LAN, such as IPv6 addresses from your provider's delegated prefix, count as external, so their traffic shows up as transit until a subnet label with **Internal network** checked covers them. Within a few minutes of traffic, the device's health card suggests the IPv6 prefix with an **Add as internal network** button; add public IPv4 LAN addresses as a subnet label yourself.",
    "`maxlife=60` reports long connections every minute. Without it, softflowd reports a connection only when it goes idle or ends.",
    "If software or hardware flow offloading is on (Network → Firewall), offloaded connections bypass softflowd and are undercounted. Turning offloading off costs routing speed.",
    "The commands keep their settings in their own softflowd instance, softflowd.eddymeter, and replace it each time, so pasting them twice or switching ports doesn't send every flow twice. Other instances are left alone.",
    "The commands use apk on OpenWrt 25.12 and opkg on 24.10 to install softflowd.",
    "Within two minutes, the router shows up on the Devices page waiting for approval. Its flows are stored once an admin approves it.",
  ],
  snmp: [
    "Optional: once the router is approved, open it on the Devices page and fill in **SNMP**. Eddymeter then writes commands that install snmpd and turn on read-only SNMP. An SNMPv2c community works only from this server's address.",
  ],
  snmpScript: {
    setup:
      "Paste these into the router's shell. Pasting them again replaces the community or user rather than adding another. SNMPv3 needs the snmpd-ssl package; if snmpd-nossl is installed, remove it first. snmpd can't limit an SNMPv3 user to one address, so its keys protect it.",
    restrict:
      "OpenWrt's default snmpd configuration lets any address read the router with the community public. Unless something else reads the router with it, limit it to the router itself.",
    undo: "Stops Eddymeter from reading the router. If nothing else uses SNMP, also run `/etc/init.d/snmpd disable` and `/etc/init.d/snmpd stop`.",
  },
  docs: "exporters/openwrt",
  // softflowd reports the captured interface as both input and output.
  directionFrom: "addresses",
  verification: { status: "vendor-docs", versions: "OpenWrt 24.10 and 25.12" },
};
