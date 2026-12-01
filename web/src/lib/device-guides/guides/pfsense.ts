import type { StepsGuide } from "../types";

/** pfSense CE and Plus: the softflowd package under Services → softflowd, set up in the web GUI. */
export const pfsense: StepsGuide = {
  id: "pfsense",
  label: "pfSense",
  group: "router",
  vendorHint: "pfSense",
  protocols: ["IPFIX", "NetFlow v9", "NetFlow v5"],
  // softflowd has no default collector port; use Eddymeter's usual one.
  defaultPort: 2055,
  summary:
    "Web GUI settings for the softflowd package that send the firewall's LAN flows to Eddymeter as IPFIX. Written for pfSense CE 2.9.2; the same on pfSense Plus.",
  kind: "steps",
  setup: [
    "Install the package: **System → Package Manager → Available Packages**, find **softflowd**, click its **Install** button, and confirm.",
    "Go to **Services → softflowd** and set **Enable softflowd** to `Enabled`.",
    "**Interface**: select every internal interface (LAN, OPT, VLANs) with hosts on it. Don't select the WAN.",
    "**Host**: `{address}` (an IP address; type an IPv6 address without brackets). **Port**: `{port}`.",
    "**Netflow version**: `10` (IPFIX, the default). Leave **Birectional Flow** off and **Sample** at `0`.",
    "**Flow Tracking Level**: `Full`. **Flow Timestamp Precision**: `Milliseconds`.",
    "Under **Timeout Values**, set **Maximum Lifetime** to `60`, so long connections are reported every minute. Leave the other timeouts empty.",
    "Click **Save**.",
  ],
  notes: [
    "Once the firewall is approved, set **Direction from** to **Addresses** on its **Interfaces** tab: softflowd reports the interface it captures on as both input and output, so Eddymeter tells inbound from outbound by whether addresses are internal.",
    "Public addresses on the LAN, such as IPv6 addresses from your provider's delegated prefix, count as external, so their traffic shows up as transit until a subnet label with **Internal network** checked covers them. Within a few minutes of traffic, the device's health card suggests the IPv6 prefix with an **Add as internal network** button; add public IPv4 LAN addresses as a subnet label yourself.",
    "softflowd numbers the selected interfaces 1, 2, 3 and lists them at the top of **Services → softflowd**. Name them to match on the device's **Interfaces** tab.",
    "Capturing on the internal interfaces records each connection once, before NAT, with the internal host's address. The WAN would record the same connections again with the firewall's public address.",
    "Traffic between two selected internal interfaces, such as between VLANs, is recorded on both and counts twice.",
    "**Host** takes one collector: if softflowd already sends flows elsewhere, this replaces it.",
    "Within two minutes, the firewall shows up on the Devices page waiting for approval. Its flows are stored once an admin approves it.",
  ],
  check: [
    "**Status → Services** shows **softflowd** running, and **Services → softflowd** lists one interface number for each selected interface.",
    "Under **Diagnostics → Command Prompt**, `softflowctl -c /var/run/softflowd.igc1.ctl statistics` (with the LAN's port from **Interfaces → Assignments** instead of `igc1`) shows flow counts that grow.",
    "The firewall appears under **Waiting for approval** on the Devices page. If it doesn't, check that UDP port {port} is open from the firewall to {address}.",
  ],
  undo: [
    "Go to **Services → softflowd**, set **Enable softflowd** to `Disabled`, and click **Save**. To remove it, uninstall **softflowd** under **System → Package Manager → Installed Packages**.",
    "If softflowd sent flows to another collector before, set **Host** and **Port** back to it instead.",
  ],
  snmp: [
    "Skip SNMP for this firewall: softflowd numbers interfaces 1, 2, 3 in the order selected, not as SNMP does, so SNMP's names would land on the wrong interfaces. Name the interfaces by hand instead.",
    "To poll it anyway: under **Services → SNMP**, check **Enable**, set a long random **Read Community String**, check the **MibII** module, set **Bind Interfaces** to the interface {address} reaches, and click **Save**. pfSense's SNMP is read-only and v1/v2c only.",
    "Under **Firewall → Rules**, on that interface's tab, add a rule that passes UDP from {address} to **This Firewall (self)** port 161, then one that blocks UDP from any source to **This Firewall (self)** port 161. Add them with the up-arrow **Add** button (or drag them up and click **Save**) so both are above **Default allow LAN to any rule**, then click **Apply Changes**.",
    "Once the firewall is approved, enter **SNMP v2c** and the community on its **SNMP & setup** tab in Eddymeter.",
  ],
  docs: "exporters/pfsense",
  // softflowd reports the captured interface as both input and output.
  directionFrom: "addresses",
  verification: { status: "vendor-docs", versions: "pfSense CE 2.9.2" },
};
