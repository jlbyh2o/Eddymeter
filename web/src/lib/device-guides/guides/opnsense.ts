import type { StepsGuide } from "../types";

/** OPNsense: the built-in NetFlow export under Reporting → NetFlow, set up in the web GUI. */
export const opnsense: StepsGuide = {
  id: "opnsense",
  label: "OPNsense",
  group: "router",
  vendorHint: "OPNsense",
  protocols: ["NetFlow v9", "NetFlow v5"],
  defaultPort: 2055,
  summary:
    "Web GUI settings that send the firewall's NetFlow v9 to Eddymeter. Written for OPNsense 26.7.10 and later.",
  kind: "steps",
  setup: [
    "In the OPNsense web GUI, go to **Reporting → NetFlow**, **Capture** tab, and turn on **advanced mode** to show the timeouts.",
    "**Listening interfaces**: select every internal interface (LAN, OPT, VLANs) and each Ethernet WAN. Select the port that VLANs run on only if it also carries untagged traffic of its own, such as an untagged LAN.",
    "**NAT interfaces**: select each WAN you selected above, so traffic is recorded once, from the inside: before NAT on the way out and after NAT is undone on the way in.",
    "**Version**: `v9` (the default). Version 5 carries no IPv6.",
    "**Destinations**: add address **{address}** with port **{port}**, typed as `address:port` (an IPv6 address goes in brackets, as in `[2001:db8::10]:2055`), and press Enter.",
    "**Active Timeout**: `60` seconds, so long connections are reported every minute rather than every 30 minutes (the default, `1800`). Leave **Inactive Timeout** at `15`.",
    "Leave **Capture local** as it is: it feeds OPNsense's own Insight reports and doesn't change what this server receives.",
    "Click **Apply**.",
  ],
  notes: [
    "OPNsense 26.7.10 and later count each packet once, on the first selected interface it passes, so selecting every interface doesn't double-count. Older releases count it on every interface: there, select the internal interfaces only and leave the WAN out.",
    "Don't select a WAN under **Listening interfaces** without also selecting it under **NAT interfaces**: inbound traffic would then be recorded with the firewall's public address instead of the internal host's.",
    "NetFlow can't capture on PPPoE, WireGuard, OpenVPN, or other non-Ethernet interfaces. Their traffic is still recorded where it crosses an internal interface.",
    "Traffic addressed to the firewall itself, such as DNS queries, is reported with `lo0` as its output interface. Give `lo0` the **Ignore** role in Eddymeter.",
    "Within 10 minutes, once OPNsense sends its first template, the firewall shows up on the Devices page waiting for approval. Its flows are stored once an admin approves it.",
  ],
  check: [
    "**Reporting → NetFlow → Cache** lists a `netflow_` entry for each selected interface, with a growing packet count.",
    "**System → Diagnostics → Services** shows **NetFlow Distributor** (`samplicate`) running.",
    "The firewall appears under **Waiting for approval** on the Devices page. If it doesn't, check that UDP port {port} is open from the firewall to {address}.",
  ],
  undo: [
    "Go to **Reporting → NetFlow**, remove this server's entry (address {address}, port {port}) from **Destinations**, and click **Apply**. Other destinations, and Insight if **Capture local** is on, keep their flows.",
    "With no destinations left, OPNsense stops NetFlow export.",
  ],
  snmp: [
    "Optional: install the **os-net-snmp** plugin under **System → Firmware → Plugins**.",
    "Under **Services → Net-SNMP → SNMPv3 Users**, add a user with a **Password** and an **Encryption Key** of 8 to 64 characters each, and leave **Allow Write Access** off.",
    "On the **General** tab, leave **SNMP Community** empty (so SNMPv2c stays off), set **Listen IPs** to the firewall address that {address} reaches, check **Enable SNMP Service**, and click **Save**.",
    "The plugin can't limit SNMP to one client. Under **Firewall → Rules**, on that interface, add a rule that passes UDP from {address} to **This Firewall** port 161, then a rule that blocks UDP from any source to **This Firewall** port 161. New rules go below the existing ones, so move both above the rules that allow other traffic, such as **Default allow LAN to any rule** (drag them, or lower their **Sequence**). Add the block rule on every other interface whose hosts can reach the firewall.",
    "Once the firewall is approved, enter the user on its **SNMP & setup** tab in Eddymeter: SNMPv3, **authPriv**, authentication **SHA (SHA-1)** with the password as its key, and privacy **AES (128-bit)** with the encryption key. If **Listen IPs** isn't the address the firewall sends flows from, enter it as the **Address**.",
  ],
  docs: "exporters/opnsense",
  verification: { status: "vm", versions: "OPNsense 26.7.10" },
};
