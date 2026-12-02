# pfSense

pfSense exports flows through the **softflowd** package, which captures
packets on the interfaces you select and sends **IPFIX** (or NetFlow v9 or
v5) to a collector. SNMP is built in, under **Services → SNMP**. Both are set
up in the web GUI, so this guide is a list of settings rather than commands.

This guide is written for **pfSense CE 2.9.2** with the softflowd package
1.2.6 (softflowd 1.0.0). The package and its settings are the same on
**pfSense Plus** (26.07.2); Plus also has a built-in exporter, described
under [pfSense Plus](#pfsense-plus-packet-flow-data).

softflowd reports the interface it captures on as both the input and the
output interface of every flow, so Eddymeter can't tell inbound from outbound
traffic by interface. This guide relies on Eddymeter deriving each flow's
direction from its addresses instead; see
[Direction](#direction-from-addresses).

## Setup

The quickest way is Eddymeter's built-in guide: open
**Devices → Add a device** and choose **pfSense** (or, for a firewall that is
already sending flows, set its device type on its **SNMP & setup** tab) to
see these steps with your server's address and port filled in.

1. Install the package: go to **System → Package Manager → Available
   Packages**, find **softflowd**, click its **Install** (plus) button, and
   confirm.
2. Go to **Services → softflowd** and set:

| Setting | Value | Why |
|---|---|---|
| **Enable softflowd** | Enabled | |
| **Interface** | Every internal interface (LAN, OPT, VLANs) with hosts on it; not the WAN | Records each connection once, before NAT, with the internal host's own address. See [Which interfaces to select](#which-interfaces-to-select). |
| **Host** | `192.0.2.2` | Your Eddymeter server's address. It must be an IP address, not a name; type an IPv6 address without brackets. |
| **Port** | `2055` | Eddymeter's flow port. |
| **Sample** | `0` (the default) | Records every packet. |
| **Max Flows** | Leave empty (8192), or raise it on a busy firewall | See [Known quirks](#known-quirks). |
| **Netflow version** | `10` (IPFIX, the default) | IPFIX and v9 carry IPv6; v5 doesn't. |
| **Birectional Flow** (spelled so in the GUI) | Off | Eddymeter reads only the forward half of a bidirectional record, so replies would be lost. |
| **Flow Tracking Level** | `Full` | Records addresses, ports, and protocol. `Proto` and `IP` drop the ports. |
| **Flow Timestamp Precision** | `Milliseconds` | Absolute start and end times. `None` stamps every flow with the firewall's boot time. |
| **Maximum Lifetime** | `60` | Reports long connections every minute. Without it, softflowd reports a connection only when it goes idle or ends, so a large download shows up late and all at once. |
| Other timeouts | Leave empty | softflowd's defaults. |

Click **Save**. pfSense starts one softflowd process per selected interface
and lists the interface numbers it gave them at the top of the page (see
[Known quirks](#known-quirks)).

Within two minutes, the firewall appears on Eddymeter's **Devices** page
under **Waiting for approval**. Approve it and name it, then open its
**Interfaces** tab (admins only):

- set **Direction from** to **Addresses**; the tab suggests it once the
  device's type is **pfSense** (see [Direction](#direction-from-addresses));
- name each interface after the list on **Services → softflowd**, such as
  `1` → `LAN`, `2` → `VLAN20`.

**Host** takes one collector. If softflowd already sends flows somewhere
else, setting it to Eddymeter replaces that collector.

### Which interfaces to select

Each selected interface gets its own softflowd process, which sees packets
in both directions as they cross that interface. pfSense translates internal
addresses to its public address (NAT) as traffic leaves the WAN, so:

- **An internal interface** sees each connection between one of its hosts
  and the internet once, with the host's own address: the request as it
  arrives and the reply as it leaves. softflowd reports the two directions
  as two records.
- **The WAN** sees the same connections again, after NAT, with the
  firewall's public address instead of the internal host's. Selecting it
  counts every internet connection twice, and the WAN half can't be
  attributed to a host. Don't select it.

What isn't recorded with the WAN left out: traffic the firewall itself
exchanges with the internet (package updates, its DNS resolver's upstream
queries, VPN tunnels it terminates on the WAN).

Traffic between two selected internal interfaces, such as between two
VLANs, passes both and is recorded on each, so it counts twice. Eddymeter's
[counting checks](../devices.md#counting-checks) warn about this if there's
enough of it. To avoid it, leave out an interface whose traffic goes mostly
to the other internal networks rather than to the internet.

### Which version

Keep **10** (IPFIX), the default. NetFlow **9** works the same. Version
**5** carries no IPv6 and drops IPv6 traffic. **PSAMP** sends a record per
sampled packet, and **1** is obsolete.

### Direction from addresses

Eddymeter normally tells outbound from inbound traffic by the roles of each
flow's input and output interfaces (see [Interfaces and roles](../interfaces.md)).
softflowd puts the same interface in both fields, so interface roles alone
would mark every flow *internal*.

With **Direction from** set to **Addresses** on the firewall's
**Interfaces** tab, Eddymeter instead checks whether each flow's addresses
are internal: private, link-local, loopback, multicast, and broadcast
addresses, and [subnet labels](../subnet-labels.md) marked **Internal
network** (see [Direction from addresses](../interfaces.md#direction-from-addresses)).
A flow from an internal host to an external address is **outbound**, the
reverse is **inbound**, and a flow to or from the address the firewall
exports from is **router**. Traffic to the firewall's other addresses, such
as a VLAN's gateway address, counts as **internal**. Capturing on the
internal interfaces only, as above, is what makes this work: each connection
is recorded once, with real internal addresses.

If your internal networks use public addresses, add them as subnet labels
with **Internal network** checked. This includes IPv6: with IPv6 on the LAN,
hosts usually get public addresses from the prefix your provider delegates
(see **Status → Interfaces**), so add that prefix as a label, or their
IPv6 traffic shows up as **transit**. Once the firewall has sent a few
minutes of traffic, its health card (**Overview & health** tab)
[suggests the prefix](../devices.md#suggested-internal-networks): click
**Add as internal network** to create the label.

## Check

On the firewall:

- **Status → Services** shows **softflowd** (Netflow export daemon) running.
- **Services → softflowd** lists the interface numbers in use, one per
  selected interface.
- Under **Diagnostics → Command Prompt**, run
  `softflowctl -c /var/run/softflowd.igc1.ctl statistics`, replacing `igc1`
  with the LAN's network port (listed under **Interfaces → Assignments**).
  It shows how many flows softflowd has seen and exported; run it again
  after a minute and the counts should grow.

In Eddymeter, the firewall appears on the **Devices** page under **Waiting
for approval** within two minutes of its first export. If it doesn't, check
that UDP port 2055 (or the port you chose) is open from the firewall to the
Eddymeter server.

## Undo

Go to **Services → softflowd**, set **Enable softflowd** to **Disabled**, and
click **Save**. softflowd stops and sends nothing more. To remove it
altogether, uninstall **softflowd** under
**System → Package Manager → Installed Packages**.

If softflowd sent flows to another collector before, set **Host** and
**Port** back to that collector instead of disabling it.

## SNMP (optional)

**Eddymeter's SNMP polling can't name softflowd's interfaces.** The package
numbers the interfaces it captures on 1, 2, 3, in the order they're listed
on **Services → softflowd**, while SNMP reports FreeBSD's interface indexes,
which are numbered differently. Polling pfSense would put SNMP's names on the
wrong interfaces. Name the interfaces by hand instead, as in
[Setup](#setup); a name you type always overrides SNMP's.

If you want to poll pfSense anyway, for example to see its interface list
from Eddymeter, turn on SNMP read-only and limit it to Eddymeter's address.
pfSense's SNMP daemon (bsnmpd) speaks SNMP v1 and v2c only; there is no
SNMPv3, so the community travels in clear text.

1. Go to **Services → SNMP** and set:
   - **Enable**: check **Enable the SNMP Daemon and its controls**;
   - **Polling Port**: `161` (the default);
   - **Read Community String**: a long random string instead of `public`.
     pfSense offers no write community, so SNMP is read-only;
   - **SNMP Modules**: **MibII** (interface names and speeds); the others
     aren't needed for Eddymeter;
   - **Bind Interfaces**: only the interface the Eddymeter server reaches
     the firewall on, such as **LAN**, instead of **All**.

   Click **Save**.
2. bsnmpd can't limit SNMP to one client, so limit it with firewall rules.
   Under **Firewall → Rules**, on the tab of the interface you bound SNMP
   to, add:
   - a **Pass** rule: protocol UDP, source `192.0.2.2`, destination
     **This Firewall (self)**, destination port 161;
   - below it, a **Block** rule: protocol UDP, source any, destination
     **This Firewall (self)**, destination port 161.

   pfSense applies the first rule that matches, from the top. Add the rules
   with the **Add** button that has the up arrow, which puts a rule at the
   top of the list, or drag them there and click **Save**, so that both sit
   above **Default allow LAN to any rule**; otherwise that rule matches
   first and every LAN host can query SNMP. Keep the pass rule above the
   block rule, then click **Apply Changes**. If the Eddymeter server reaches
   the firewall through its WAN from a private address, also clear **Block
   private networks** on the WAN's interface page, which drops those
   requests before any rule.
3. In Eddymeter, open the firewall on the **Devices** page, go to its
   **SNMP & setup** tab, and enter **SNMP v2c** with the community. If
   **Bind Interfaces** isn't the address the firewall sends flows from,
   enter the bound address as the **Address**.

### Check SNMP

Click **Test** on the device's SNMP settings in Eddymeter. It should list
the firewall's interfaces by name (`igc0`, `igc1`, `lo0`, and so on). From
another host, the same SNMP query should time out.

### Remove SNMP

Uncheck **Enable** under **Services → SNMP** and click
**Save** (or, if something else uses SNMP, just change the community), then
delete the two firewall rules and apply the changes.

## pfSense Plus: Packet Flow Data

pfSense Plus 24.03 and later can also export flows without a package, from
the firewall's state table, under **Firewall → Packet Flow Data** (NetFlow v5
or IPFIX). Netgate recommends it over softflowd on Plus. It isn't available
on pfSense CE, and this guide doesn't cover it yet: from FreeBSD's `pflow`
source, it reports a connection only when its firewall state ends, so a
long connection arrives all at once when it closes. The softflowd setup
above works on Plus as well.

## Known quirks

- **Interface numbers.** softflowd reports the number pfSense gives each
  selected interface (1, 2, 3, in the order listed on
  **Services → softflowd**), not FreeBSD's interface index, as both the input
  and output interface of every flow. Changing the selection can renumber
  the interfaces; rename them in Eddymeter to match.
- **Selecting a VLAN's parent port.** softflowd reads 802.1Q-tagged frames,
  so a capture on a port that carries VLANs can also record the VLANs'
  traffic. Select either the parent port or its VLAN interfaces, not both.
  If the parent port also carries an untagged LAN, select only it; VLAN
  traffic is then recorded under the parent's number.
- **No NAT fields.** Captured on the internal interfaces, records carry
  internal addresses only; the firewall's public address doesn't appear in
  forwarded traffic.
- **Templates and timing.** Every softflowd process sends its templates with
  its first export packet and then with every 16th, all with observation
  domain 0 and the same template IDs, which is harmless since the processes
  share their settings. A new firewall is recognized at once, but after
  Eddymeter restarts, a quiet interface's records can wait several minutes
  for a template, and Eddymeter keeps them only for 2 minutes, so a few
  minutes of such an interface may be lost. softflowd checks for flows to
  report once a minute, so with
  **Maximum Lifetime** `60` a flow reaches Eddymeter one to two minutes after
  it starts.
- **No sampling.** With **Sample** at `0`, softflowd counts every packet and
  records carry no sampling rate.
- **Flow table size.** Each softflowd process tracks up to 8192 flows at
  once by default (**Max Flows**). Beyond that it reports the least recently
  active flows early, so nothing is lost, but a busy firewall sends more
  records. Raise it (for example to `65536`) if
  `softflowctl ... statistics` shows many flows expired for that reason.
- **Hardware offloading.** pfSense turns off hardware TCP segmentation
  (TSO) and large receive offloading (LRO) by default under
  **System → Advanced → Networking**, and Netgate recommends keeping them
  off on a firewall. With either on, softflowd can see several packets merged
  into one, so packet counts come out low (byte counts stay right).
- **Inline IPS (netmap).** Netgate's documentation doesn't say whether a
  packet capture on an interface running Suricata or Snort in inline IPS
  mode, which uses netmap, sees all of its traffic. If such an interface
  shows no flows, try the IPS in legacy mode or capture on another internal
  interface.
- **Source address.** pfSense sends flows from its address on the interface
  that faces the Eddymeter server. That is the address Eddymeter identifies
  the device by, and polls over SNMP unless you enter another.

## Sources

The flow export settings were **tested in a virtual machine on pfSense CE
2.9.2** (softflowd package 1.2.6_4): softflowd runs one instance on the LAN
as `-i 1:vtnet1`, and with **Direction from → Addresses** downloads and
uploads are recorded once each, with the LAN host as the internal host.
Flows a device exports before it is approved aren't stored, so approve the
firewall before checking totals. The SNMP steps and pfSense Plus follow the
documentation below and are untested. It follows:

- [Exporting NetFlow with softflowd](https://docs.netgate.com/pfsense/en/latest/recipes/netflow-with-softflowd.html)
  and the [package list](https://docs.netgate.com/pfsense/en/latest/packages/package-list.html)
  (Netgate documentation, updated December 2025, current for CE 2.9 and
  Plus 26.07)
- The softflowd package source, pfSense-pkg-softflowd 1.2.6_4:
  [softflowd.xml](https://github.com/pfsense/FreeBSD-ports/blob/db44fb0e12399303d4104b0aa6eec5c51f9ddc9c/net-mgmt/pfSense-pkg-softflowd/files/usr/local/pkg/softflowd.xml)
  (the settings and their help text) and
  [softflowd.inc](https://github.com/pfsense/FreeBSD-ports/blob/db44fb0e12399303d4104b0aa6eec5c51f9ddc9c/net-mgmt/pfSense-pkg-softflowd/files/usr/local/pkg/softflowd.inc)
  (how it starts softflowd and numbers the interfaces)
- softflowd 1.0.0, the version the package installs:
  [softflowd(8)](https://github.com/irino/softflowd/blob/softflowd-1.0.0/softflowd.8),
  [softflowd.h](https://github.com/irino/softflowd/blob/softflowd-1.0.0/softflowd.h)
  (default timeouts), and
  [ipfix.c](https://github.com/irino/softflowd/blob/softflowd-1.0.0/ipfix.c)
  (interface fields and template refresh)
- [SNMP](https://docs.netgate.com/pfsense/en/latest/services/snmp.html)
  (Netgate documentation) and the SNMP settings in the pfSense CE source:
  [services_snmp.php](https://github.com/pfsense/pfsense/blob/9363ac5b8651a1c7a333180425ce7719070f95f9/src/usr/local/www/services_snmp.php)
  and `services_snmpd_configure()` in
  [services.inc](https://github.com/pfsense/pfsense/blob/9363ac5b8651a1c7a333180425ce7719070f95f9/src/etc/inc/services.inc)
  (community only, write access disabled)
- [Rule Methodology](https://docs.netgate.com/pfsense/en/latest/firewall/rule-methodology.html),
  [Introduction to the Firewall Rules screen](https://docs.netgate.com/pfsense/en/latest/firewall/rule-list-intro.html),
  and [Firewall Rule Configuration](https://docs.netgate.com/pfsense/en/latest/firewall/configure.html)
  (rule order, adding and moving rules, **Block private networks**)
- [Advanced Configuration Options: Networking](https://docs.netgate.com/pfsense/en/latest/config/advanced-networking.html)
  (hardware offloading)
- [Firewall Packet Flow Data](https://docs.netgate.com/pfsense/en/latest/firewall/pflow.html)
  (pfSense Plus 24.03 and later), FreeBSD's
  [pflow(4)](https://man.freebsd.org/cgi/man.cgi?query=pflow&sektion=4),
  and [pf.c](https://github.com/freebsd/freebsd-src/blob/ba70b704053f4a36514344a2cb7003ad11e06c60/sys/netpfil/pf/pf.c)
  (states are exported as they're removed)
- [Versions of pfSense software](https://docs.netgate.com/pfsense/en/latest/releases/versions.html):
  CE 2.9.2 and Plus 26.07.2, released November 2026

No public, redistributable capture of softflowd's exports was found, so
Eddymeter has no decode test fixture for it yet.

If it doesn't work on your firewall, please
[report a device guide problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml).
