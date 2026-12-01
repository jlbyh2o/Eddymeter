# OPNsense

OPNsense has NetFlow export built in, under **Reporting → NetFlow**. It
exports **NetFlow v9** (IPv4 and IPv6) or NetFlow v5 (IPv4 only); it doesn't
export IPFIX. SNMP comes from the **os-net-snmp** plugin. Both are set up in
the web GUI, so this guide is a list of settings rather than commands.

This guide is written for **OPNsense 26.7.10 and later**. Release 26.7.10
changed how NetFlow counts traffic on NAT interfaces; see
[Older releases](#older-releases) if you run an earlier one.

## Setup

The quickest way is Eddymeter's built-in guide: open
**Devices → Add a device** and choose **OPNsense** (or, for a firewall that is
already sending flows, set its device type on its **SNMP & setup** tab) to
see these steps with your server's address and port filled in.

In the OPNsense web GUI, go to **Reporting → NetFlow**, open the **Capture**
tab, and turn on **advanced mode** to show the timeouts. Then set:

| Setting | Value | Why |
|---|---|---|
| **Listening interfaces** | Every internal interface (LAN, OPT, VLANs) and each Ethernet WAN | Each packet is recorded on the first selected interface it passes. Select the port that VLANs run on only if it also carries untagged traffic; see [VLANs](#known-quirks). |
| **NAT interfaces** | Each WAN selected above | Records internet traffic from the inside, with internal host addresses. See [Which interfaces to select](#which-interfaces-to-select). |
| **Capture local** | Leave as it is | Feeds OPNsense's own Insight reports only. See [Insight](#insight-opnsenses-own-reports). |
| **Version** | `v9` (the default) | v9 carries IPv6; v5 doesn't. |
| **Destinations** | `192.0.2.2:2055`, then Enter | Your Eddymeter server's address and flow port. An IPv6 address goes in brackets: `[2001:db8::10]:2055`. |
| **Active Timeout** | `60` | Reports long connections every minute. With the default of `1800` (30 minutes), a large download shows up late and all at once. |
| **Inactive Timeout** | `15` (the default) | Reports a connection 15 seconds after it goes quiet. |

Click **Apply**. Within 10 minutes (once OPNsense sends its first template;
see [Known quirks](#known-quirks)), the firewall appears on Eddymeter's
**Devices** page under **Waiting for approval**. Approve it, name it, and
check its interface roles: the WAN as **WAN**, the internal interfaces and
VLANs as **LAN**, and `lo0` as **Ignore** (see
[Interfaces and roles](../interfaces.md) and the
[quirks](#known-quirks) below).

### Which interfaces to select

OPNsense runs one NetFlow probe per selected interface. A probe sees packets
as they arrive from the wire (ingress) and as they leave to it (egress).
Since 26.7.10, a packet is recorded only once, by the first probe it
passes, so selecting every interface doesn't count traffic twice. What
changes with each choice is *where* a packet is recorded, and so which
addresses and interfaces the record carries:

- **An internal interface** records traffic in both directions. A LAN host's
  request to the internet is recorded as it arrives on the LAN, before
  source NAT, with the host's own address. The reply is recorded as it
  leaves to the LAN, after NAT has been undone, again with the host's
  address, with the WAN as its input interface and the LAN as its output
  interface. Eddymeter sees an **Outbound** and an **Inbound** record for
  the internal host.
- **A WAN that is also under NAT interfaces** records only what leaves
  through it. Forwarded traffic has already been recorded on the internal
  interface, so this adds only traffic that the firewall itself sends to the
  internet (Eddymeter's **Router** direction).
- **A WAN that is *not* under NAT interfaces** records arriving packets
  before NAT is undone, so replies from the internet are recorded with the
  firewall's public address instead of the internal host's, and they're no
  longer recorded on the LAN. Avoid this.

So select every interface, and put each WAN under **NAT interfaces** too.
Leaving the WAN out entirely also works: forwarded traffic is counted the
same, but the firewall's own internet traffic is missing.

Eddymeter's [counting checks](../devices.md#counting-checks) warn if a device
reports the same conversation twice, which is what an older release with a
WAN selected looks like.

### Is there an egress-only setting?

Yes: **NAT interfaces** is OPNsense's egress-only setting (it was called
**WAN interfaces** before 26.7.10, and "Egress only" in older documentation).
Interfaces listed there record only packets leaving through them. It applies
only to interfaces that are also under **Listening interfaces**. There is no
setting for ingress-only.

### Which NetFlow version

Choose **v9**. It's OPNsense's default and the only version that carries
IPv6. Version 5 drops IPv6 traffic entirely. Neither version reports
post-NAT addresses; selecting the WAN under **NAT interfaces** is what keeps
the internal host's address in the records.

### Insight (OPNsense's own reports)

**Capture local** sends the same flows to a collector on the firewall itself
(`127.0.0.1:2056`), which feeds **Reporting → Insight**. It's independent of
Eddymeter: turning it on or off doesn't change what Eddymeter receives, and
both receive every record. OPNsense adds `127.0.0.1:2056` to
**Destinations** when it's on; leave that entry alone.

The interface, NAT interface, version, and timeout settings are shared, so
changing them for Eddymeter also changes Insight's numbers. The 60-second
active timeout is fine for Insight, which averages over 30 seconds or more.

### Older releases

Before 26.7.10, OPNsense recorded a packet once on *each* selected interface
it passed, so a LAN host's traffic to the internet was recorded on both the
LAN and the WAN. On those releases:

- select only the internal interfaces under **Listening interfaces**, and
  leave **WAN interfaces** empty;
- traffic routed between two selected internal interfaces (for example,
  between VLANs) is still recorded twice. Upgrade, or mark one side's
  interfaces **Ignore** in Eddymeter.

## Check

On the firewall:

- **Reporting → NetFlow → Cache** lists a `netflow_` entry for each selected
  interface, such as `netflow_igb0`, with a packet count that grows when you
  click **Refresh**. A missing entry means OPNsense couldn't capture on that
  interface (see [Known quirks](#known-quirks)).
- **System → Diagnostics → Services** shows **NetFlow Distributor**
  (`samplicate`) running. It copies the flows to each destination.

In Eddymeter, the firewall appears on the **Devices** page under **Waiting for
approval** within 10 minutes of its first export. If it doesn't, check
that UDP port 2055 (or the port you chose) is open from the firewall to the
Eddymeter server.

## Undo

Go to **Reporting → NetFlow**, remove `192.0.2.2:2055` from **Destinations**,
and click **Apply**. Other destinations, and Insight if **Capture local** is
on, keep receiving flows. With no destinations left, OPNsense stops NetFlow
export altogether.

## SNMP (optional)

Turning on read-only SNMP lets Eddymeter read interface names, descriptions,
and speeds instead of you entering them by hand (see
[SNMP polling](../snmp.md)).

1. Install the **os-net-snmp** plugin under
   **System → Firmware → Plugins**. It adds **Services → Net-SNMP**.
2. On the **SNMPv3 Users** tab, add a user:
   - **Username**: for example `eddymeter`;
   - **Password**: the authentication key, 8 to 64 characters;
   - **Encryption Key**: the privacy key, 8 to 64 characters;
   - **Allow Write Access**: off, so the user is read-only.

   The plugin uses SHA-1 authentication and AES-128 encryption for every
   user; you can't choose others.
3. On the **General** tab:
   - leave **SNMP Community** empty, so SNMPv2c stays off;
   - set **Listen IPs** to the firewall address that the Eddymeter server
     reaches, such as its LAN address;
   - check **Enable SNMP Service** and click **Save**.
4. The plugin has no setting that limits SNMP to one client, so limit it with
   firewall rules. Under **Firewall → Rules**, on the interface the Eddymeter
   server is on, add:
   - a **Pass** rule: protocol UDP, source `192.0.2.2`, destination
     **This Firewall**, destination port 161;
   - below it, a **Block** rule: protocol UDP, source any, destination
     **This Firewall**, destination port 161.

   New rules are added below the existing ones, so move both above the
   rules that allow other traffic, such as **Default allow LAN to any
   rule**: drag them up, or give them a lower **Sequence** number. Otherwise
   the allow rule matches first and every LAN host can query SNMP. If the
   Eddymeter server reaches the firewall through its WAN from a private
   address, also clear **Block private networks** under
   **Interfaces → WAN**, which drops those requests before any rule. Rules apply per interface,
   so add the same block rule on every other interface whose hosts can
   reach the firewall (other LANs, VLANs, VPNs), then apply the changes.
5. In Eddymeter, open the firewall on the **Devices** page, go to its
   **SNMP & setup** tab, and enter: **SNMPv3**, security level **authPriv**, the username,
   authentication **SHA (SHA-1)** with the password as its key, and privacy
   **AES (128-bit)** with the encryption key. Leave **Address** blank if the
   firewall sends flows from its **Listen IPs** address; otherwise enter that
   address.

If you must use SNMPv2c instead, set **SNMP Community** on the **General**
tab to a long random string and use the same firewall rules. The community
travels in clear text and, like the user, isn't limited to any address by the
plugin itself.

### Check SNMP

Click **Test** on the device's SNMP settings in Eddymeter. It should list the
firewall's interfaces by name (`igb0`, `vlan01`, `lo0`, and so on). From
another host, the same SNMP query should time out.

### Remove SNMP

Delete the user on the **SNMPv3 Users** tab and save (and clear **SNMP
Community** if you set one). If nothing else uses SNMP, uncheck **Enable SNMP
Service** or remove the plugin. Then delete the two firewall rules.

## Known quirks

- **Interface numbers match SNMP.** Records carry the kernel's interface
  index for both the input and output interface, the same `ifIndex` that
  Net-SNMP reports, so SNMP names line up with flow records. Interface `0`
  is the firewall itself (traffic it sends).
- **Traffic to the firewall uses `lo0`.** A packet addressed to the
  firewall, such as a DNS query to Unbound or a visit to the web GUI, is
  reported with the loopback interface `lo0` as its output interface. Mark
  `lo0` **Ignore** so this traffic doesn't show up as *unknown*.
- **Non-Ethernet interfaces can't be captured.** OPNsense captures on
  Ethernet interfaces only (including VLANs and LAGGs). Selecting a PPPoE,
  WireGuard, OpenVPN, or GIF/GRE interface has no effect: it gets no entry on
  the **Cache** tab. With a PPPoE WAN, select the internal interfaces only;
  internet traffic is still recorded there, with the PPPoE interface as the
  input or output interface. Traffic between VPN clients and the LAN is
  recorded on the LAN side; VPN clients' traffic to the internet is recorded
  only as it leaves the WAN, in one direction.
- **VLANs and their parent port.** Select the VLAN interfaces themselves.
  Received VLAN traffic passes the parent port's probe first, so if the
  parent port is selected too, traffic arriving from a VLAN is recorded with
  the parent's interface number instead of the VLAN's (traffic leaving to a
  VLAN keeps the VLAN's). Select the parent port anyway if it carries
  untagged traffic of its own, such as an untagged LAN: leaving it out would
  lose that traffic. Give the parent and its VLANs the same role so totals
  and directions stay right; only the per-VLAN split of traffic arriving
  from the VLANs is lost.
- **The firewall's own traffic is one-way.** With the WAN under **NAT
  interfaces**, what the firewall sends to the internet is recorded, but the
  replies it receives on the WAN aren't.
- **NAT.** Records carry no post-NAT addresses (NetFlow v9 here has no NAT
  fields). Recording on the internal side, as above, keeps the internal
  host's address; the firewall's public address doesn't appear in forwarded
  traffic.
- **Templates.** Each interface's probe sends its own v9 templates (ID 256
  for IPv4, 259 for IPv6, observation domain 0) every 10 minutes or every
  500 export packets, whichever comes first; OPNsense doesn't let you change
  this. When export starts, or after Eddymeter restarts, records from a
  quiet interface can wait up to 10 minutes for a template (in testing, the
  first one arrived after about 6 minutes), so a new firewall can take that
  long to appear under **Waiting for approval**. Eddymeter keeps records
  waiting for a template for 2 minutes, so the first few minutes of such an
  interface are lost, and the device's health card reports dropped data
  sets until the collector's counters reset. Busy interfaces reach
  500 export packets, and resend templates, sooner.
- **No sampling.** OPNsense records every packet, so records have no
  sampling rate.
- **Hardware offloading.** OPNsense turns off hardware CRC, TSO, and LRO by
  default under **Interfaces → Settings**, and recommends keeping them off.
  With LRO or TSO on, the probe can see several packets merged into one, so
  packet counts come out low (byte counts stay right).
- **Source address.** OPNsense sends flows from the firewall's address on
  the interface that faces the Eddymeter server. That is the address
  Eddymeter identifies the device by, and polls over SNMP unless you enter
  another.

## Sources

This guide was **tested in a virtual machine on OPNsense 26.7.10**: export
with the settings above (no double counting, internal hosts on both
directions, `lo0` for traffic to the firewall itself) and SNMPv3 with the
os-net-snmp plugin and the firewall rules above. It follows:

- [Netflow Export & Analyses](https://docs.opnsense.org/manual/netflow.html),
  [Configure Netflow Exporter](https://docs.opnsense.org/manual/how-tos/netflow_exporter.html),
  and [Using Insight](https://docs.opnsense.org/manual/how-tos/insight.html)
  (OPNsense documentation, current for 26.7)
- [OPNsense 26.7 release notes](https://docs.opnsense.org/releases/CE_26.7.html):
  26.7.10 "modify netgraph NAT accounting to prevent duplicate flow records"
- The NetFlow settings and their help text in OPNsense core 26.7.10:
  [Netflow.xml](https://github.com/opnsense/core/blob/26.7.10/src/opnsense/mvc/app/models/OPNsense/Diagnostics/Netflow.xml),
  [netflow_capture.xml](https://github.com/opnsense/core/blob/26.7.10/src/opnsense/mvc/app/controllers/OPNsense/Diagnostics/forms/netflow_capture.xml),
  and the [netflow service script](https://github.com/opnsense/core/blob/26.7.10/src/etc/rc.d/netflow)
- [ng_netflow(4)](https://man.freebsd.org/cgi/man.cgi?query=ng_netflow&sektion=4&manpath=FreeBSD+15.1-RELEASE),
  the FreeBSD NetFlow probe OPNsense uses (FreeBSD 15.1, the base of
  OPNsense 26.7)
- [Interface settings](https://docs.opnsense.org/manual/interfaces_settings.html)
  (hardware offloading) and [Rules](https://docs.opnsense.org/manual/firewall.html)
  (OPNsense documentation, current for 26.7)
- The os-net-snmp plugin, version 1.7 for OPNsense 26.7:
  [plugin source](https://github.com/opnsense/plugins/tree/26.7.10/net-mgmt/net-snmp)
  and [API reference](https://docs.opnsense.org/development/api/plugins/netsnmp.html)

No public, redistributable capture of OPNsense's NetFlow export was found,
so Eddymeter has no decode test fixture for it yet.

If it doesn't work on your firewall, please
[report a device guide problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml).
