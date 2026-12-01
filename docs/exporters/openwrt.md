# OpenWrt

OpenWrt routers export flows with the **softflowd** package. It captures the
packets on one network device and sends what it sees to Eddymeter as
**IPFIX**. SNMP comes from net-snmp's **snmpd** package.

This guide covers **OpenWrt 25.12**, which installs packages with `apk`, and
**OpenWrt 24.10**, which uses `opkg`. Both ship softflowd 1.1.0 and net-snmp
5.9.4 with the same configuration files. Older releases aren't covered.

softflowd reports the device it captures on as both the input and the
output interface of every flow, so Eddymeter can't tell inbound from outbound
traffic by interface. This guide relies on Eddymeter deriving each flow's
direction from its addresses instead: once the router is approved, set
**Direction from** to **Addresses** on its **Interfaces** tab. See
[Direction from addresses](#direction-from-addresses).

## Setup

The fastest way to configure a router is Eddymeter's built-in guide: open
**Devices → Add a device** and choose **OpenWrt** (or, for a router that is
already sending flows, set its device type on its **SNMP & setup** tab) to
get commands with your server's IP address and port filled in.

Or log in to the router over SSH and paste these commands, replacing
`192.0.2.2` with your Eddymeter server's IP address:

```sh
if command -v apk >/dev/null; then pkg=apk; add=add; else pkg=opkg; add=install; fi
[ -x /usr/sbin/softflowd ] || { $pkg update && $pkg $add softflowd; }
. /lib/functions/network.sh
network_get_device lan_dev lan; lan_dev=${lan_dev:-br-lan}
[ -d /sys/class/net/$lan_dev ] || echo "No LAN device $lan_dev: set softflowd.eddymeter.interface by hand"
uci -q delete softflowd.eddymeter
uci set softflowd.eddymeter=softflowd
uci set softflowd.eddymeter.enabled='1'
uci set softflowd.eddymeter.interface="$(cat /sys/class/net/$lan_dev/ifindex):$lan_dev"
uci set softflowd.eddymeter.host_port='192.0.2.2:2055'
uci set softflowd.eddymeter.export_version='10'
uci set softflowd.eddymeter.timeout='maxlife=60'
uci set softflowd.eddymeter.pid_file='/var/run/softflowd-eddymeter.pid'
uci set softflowd.eddymeter.control_socket='/var/run/softflowd-eddymeter.ctl'
uci commit softflowd
/etc/init.d/softflowd enable
/etc/init.d/softflowd restart
```

What the commands do:

- **Install softflowd** if it isn't installed yet, with `apk` on OpenWrt 25.12
  and `opkg` on 24.10. By hand, that's `apk update && apk add softflowd` on
  25.12, or `opkg update && opkg install softflowd` on 24.10.
- **Find the LAN's device**, `br-lan` in OpenWrt's default configuration,
  with OpenWrt's network shell functions. If the router has no such device,
  the commands say so; set `interface` by hand to `index:device` for your
  LAN's device (its index is in `/sys/class/net/<device>/ifindex`).
- **Write a softflowd instance of their own**, the UCI section
  `softflowd.eddymeter` in `/etc/config/softflowd`. The commands delete the
  section and write it again, so pasting them twice, or again with another
  port, still leaves one instance sending to one address. Other softflowd
  instances, including the package's example section, are left alone.
- **`interface`** is the device to capture on, prefixed with its interface
  index (`index:device`). softflowd puts that index in every flow, and it's
  the index SNMP reports for the device, so Eddymeter can name it.
- **`export_version='10'`** is IPFIX. softflowd also speaks NetFlow v9
  (`'9'`), which works too; NetFlow v5 can't carry IPv6 flows.
- **`timeout='maxlife=60'`** reports every flow once it has lasted 60 seconds.
  Without it, softflowd reports a connection only when it goes idle or ends,
  so a long download shows up late and all at once.
- **`pid_file` and `control_socket`** keep this instance's files apart from
  other instances'.
- **No sampling:** softflowd counts every packet. (The package's example
  section samples one packet in 100; see [Known quirks](#known-quirks).)

### Which interface to capture on

Capture on **the LAN device only**. OpenWrt translates LAN addresses to the
router's public address (NAT) as traffic leaves the WAN interface, so on
`br-lan` each connection appears once, with the LAN host's own address. On
the WAN device the same connections appear again, with the router's public
address instead. Capturing on both would count every internet connection
twice.

Capturing on `br-lan` also counts traffic between LAN hosts and the router
itself, such as DNS queries. Networks on other devices, such as a guest
network on its own bridge, aren't captured. To capture one, add a second
section by hand with another name, device, `pid_file`, and `control_socket`;
traffic routed between the two networks is then counted on both.

### Direction from addresses

Eddymeter normally tells outbound from inbound traffic by the roles of each
flow's input and output interfaces (see [Interfaces and roles](../interfaces.md)).
softflowd puts the capture device in both fields, so interface roles alone
would give every flow one direction: *internal* with `br-lan` marked LAN.

Once the router is approved, open its **Interfaces** tab (admins only) and
set **Direction from** to **Addresses**. (If you set the router's device type
to **OpenWrt** on its **SNMP & setup** tab first, the **Interfaces** tab
suggests the switch.) Eddymeter then checks whether each flow's
addresses are internal: private, link-local, loopback, multicast, and
broadcast addresses, and [subnet labels](../subnet-labels.md) marked
**Internal network** (see
[Direction from addresses](../interfaces.md#direction-from-addresses)).

- A flow from an internal host to an external address is **outbound**, the
  reverse is **inbound**, and the internal host is the LAN host either way.
- A flow to or from the address Eddymeter receives the router's exports
  from is **router**. With Eddymeter on the LAN, that's the router's LAN
  address (`192.168.1.1` by default), so LAN hosts' DNS queries to the
  router count as router traffic. Traffic to the router's other addresses
  is classified like any other address: a private one is internal, a public
  one external.
- Interface roles no longer matter, except **Ignore**, and the device's
  health no longer asks for a WAN interface. There's no need to set a role
  for `br-lan`.

Capturing on the LAN device before NAT, as above, is what makes this work:
each connection is recorded once, with the LAN host's own address.

**IPv6:** if your provider delegates an IPv6 prefix, OpenWrt gives LAN hosts
public IPv6 addresses from it by default. Those count as external, so their
traffic shows up as transit with no internal host. Once the router has sent
a few minutes of traffic, its health card (**Overview & health** tab)
[suggests the prefix](../devices.md#suggested-internal-networks): click
**Add as internal network**. To add it by hand, add the LAN's IPv6
prefix (the `scope global` address `ip -6 addr show br-lan` lists, such as
`2001:db8:1:2::1/64`, gives it: `2001:db8:1:2::/64`), or the whole prefix
your provider delegates, as a [subnet label](../subnet-labels.md) with
**Internal network** checked, and update it if your provider changes the
prefix. Do the same for public IPv4 addresses used on the LAN.

## Check

Check the router's configuration with:

```sh
uci show softflowd.eddymeter
softflowctl -c /var/run/softflowd-eddymeter.ctl statistics
uci show firewall | grep "offloading='1'"
```

`uci show` should list the `eddymeter` section with this server's address
and port in `host_port`. `softflowctl statistics` shows how many flows
softflowd has seen and exported; run it again after a minute and the counts
should grow. The last command prints nothing unless flow offloading is on
(see [Flow offloading](#flow-offloading)).

Within two minutes, the router appears on the **Devices** page under
**Waiting for approval**. Approve it, name it, and set **Direction from** to
**Addresses** on its **Interfaces** tab.

## Undo

To stop sending flows to Eddymeter:

```sh
uci -q delete softflowd.eddymeter
uci commit softflowd
/etc/init.d/softflowd restart
```

This deletes Eddymeter's softflowd instance. Other softflowd instances
restart and keep running. The package stays installed; if nothing else uses
it, remove it with `apk del softflowd` on 25.12 or `opkg remove softflowd`
on 24.10.

## Flow offloading

OpenWrt can move established connections onto a faster path:

- **Software flow offloading** (the firewall's `flow_offloading` option)
  sends a connection's packets past the normal forwarding path once its
  first packets have been through it.
- **Hardware flow offloading** (`flow_offloading_hw`, on some MediaTek
  routers) hands connections to the router's packet engine, so their packets
  never reach the CPU.

Both are off by default. softflowd only sees the packets that take the normal
path, so with offloading on, it misses most of each offloaded connection's
traffic and Eddymeter undercounts. To turn offloading off:

```sh
uci set firewall.@defaults[0].flow_offloading='0'
uci set firewall.@defaults[0].flow_offloading_hw='0'
uci commit firewall
/etc/init.d/firewall restart
```

The cost is routing speed: OpenWrt's documentation puts software offloading's
gain at typically two to three times the throughput of filtering every
packet. On a router whose CPU can't keep up with its internet connection
without offloading, choose between accurate flows and full speed. softflowd
itself also uses some CPU for every packet it captures.

## SNMP

Turning on read-only SNMP lets Eddymeter read the router's interface names
and speeds instead of you entering them by hand (see
[SNMP polling](../snmp.md)). net-snmp reports Linux's interface indexes, the
same numbers the setup commands give softflowd.

The **SNMP** tab on an OpenWrt device's page writes these commands with your
values filled in. If pasting by hand, replace `192.0.2.2` and the
`CHANGE-ME-*` placeholders first.

**Option A: SNMPv3 (recommended).** SHA-256 authentication and AES
encryption; the keys must be at least 8 characters, and you set the same
values in Eddymeter:

```sh
if command -v apk >/dev/null; then pkg=apk; add=add; else pkg=opkg; add=install; fi
$pkg update && $pkg $add snmpd-ssl
uci -q delete snmpd.eddymeter
uci -q delete snmpd.eddymeter_v2c
uci -q delete snmpd.eddymeter_view
uci -q delete snmpd.eddymeter_access
uci -q delete snmpd.eddymeter_v3
uci set snmpd.general=snmpd
[ "$(uci -q get snmpd.general.snmp_version)" = v3 ] || uci set snmpd.general.snmp_version='v1/v2c/v3'
uci set snmpd.eddymeter_v3=v3
uci set snmpd.eddymeter_v3.username='eddymeter'
uci set snmpd.eddymeter_v3.allow_write='0'
uci set snmpd.eddymeter_v3.auth_type='SHA-256'
uci set snmpd.eddymeter_v3.auth_pass='CHANGE-ME-AUTH-KEY'
uci set snmpd.eddymeter_v3.privacy_type='AES'
uci set snmpd.eddymeter_v3.privacy_pass='CHANGE-ME-PRIVACY-KEY'
uci set snmpd.general.enabled='1'
uci commit snmpd
/etc/init.d/snmpd enable
/etc/init.d/snmpd restart
```

SNMPv3 needs the `snmpd-ssl` package, net-snmp built with OpenSSL. If
`snmpd-nossl` is already installed, the install fails; replace it first with
`apk del snmpd-nossl` (or `opkg remove snmpd-nossl`). The package's init
script only reads `v3` sections when `snmp_version` in its `general` section
includes v3, which the commands set. snmpd can't limit an SNMPv3 user to one
address; its keys protect it.

**Option B: SNMPv2c.** Simpler, but the community travels in clear text. The
community works only from Eddymeter's address:

```sh
if command -v apk >/dev/null; then pkg=apk; add=add; else pkg=opkg; add=install; fi
[ -x /usr/sbin/snmpd ] || { $pkg update && $pkg $add snmpd-nossl; }
uci -q delete snmpd.eddymeter
uci -q delete snmpd.eddymeter_v2c
uci -q delete snmpd.eddymeter_view
uci -q delete snmpd.eddymeter_access
uci -q delete snmpd.eddymeter_v3
uci set snmpd.eddymeter=com2sec
uci set snmpd.eddymeter.secname='eddymeter'
uci set snmpd.eddymeter.source='192.0.2.2/32'
uci set snmpd.eddymeter.community='CHANGE-ME-COMMUNITY'
uci set snmpd.eddymeter_v2c=group
uci set snmpd.eddymeter_v2c.group='eddymeter'
uci set snmpd.eddymeter_v2c.version='v2c'
uci set snmpd.eddymeter_v2c.secname='eddymeter'
uci set snmpd.eddymeter_view=view
uci set snmpd.eddymeter_view.viewname='eddymeter'
uci set snmpd.eddymeter_view.type='included'
uci set snmpd.eddymeter_view.oid='.1'
uci set snmpd.eddymeter_access=access
uci set snmpd.eddymeter_access.group='eddymeter'
uci set snmpd.eddymeter_access.context='none'
uci set snmpd.eddymeter_access.version='any'
uci set snmpd.eddymeter_access.level='noauth'
uci set snmpd.eddymeter_access.prefix='exact'
uci set snmpd.eddymeter_access.read='eddymeter'
uci set snmpd.eddymeter_access.write='none'
uci set snmpd.eddymeter_access.notify='none'
uci set snmpd.general=snmpd
uci set snmpd.general.enabled='1'
uci commit snmpd
/etc/init.d/snmpd enable
/etc/init.d/snmpd restart
```

The community can't contain spaces, quotes, or backslashes, because the
package's init script writes it to snmpd's configuration without quotes, and
it can't be `public` or `private`, the communities of the default
configuration. For an IPv6 address, the commands use a `com2sec6` section.

Both options keep their settings in sections named `eddymeter…` and delete
all of them first, so pasting the commands again, or switching between
SNMPv3 and SNMPv2c, leaves one community or user.

**Lock down the default community.** The snmpd package's default
configuration lets any address read the router with the community `public`.
Unless something else uses it, limit it to the router itself:

```sh
uci -q set snmpd.public.source='localhost'
uci -q set snmpd.public6.source='localhost'
uci commit snmpd
/etc/init.d/snmpd restart
```

Eddymeter must reach the router's UDP port 161. OpenWrt's default firewall
allows that from the LAN but not from the WAN. If the Eddymeter server
reaches the router through its WAN (for example, an OpenWrt router behind
another router), allow its address only, replacing `192.0.2.2`:

```sh
uci set firewall.eddymeter_snmp=rule
uci set firewall.eddymeter_snmp.name='Allow-Eddymeter-SNMP'
uci set firewall.eddymeter_snmp.src='wan'
uci set firewall.eddymeter_snmp.src_ip='192.0.2.2'
uci set firewall.eddymeter_snmp.proto='udp'
uci set firewall.eddymeter_snmp.dest_port='161'
uci set firewall.eddymeter_snmp.target='ACCEPT'
uci commit firewall
/etc/init.d/firewall restart
```

To remove it: `uci delete firewall.eddymeter_snmp; uci commit firewall;
/etc/init.d/firewall restart`.

### Check or remove SNMP

Check the SNMP configuration:

```sh
uci show snmpd | grep eddymeter
grep -E '^(com2sec6?|rouser) ' /var/run/snmpd.conf
```

The second command shows the configuration the init script generated: a
`com2sec` line with Eddymeter's address for SNMPv2c, or a `rouser` line for
the SNMPv3 user, and the default community's source (`localhost` once locked
down).

To remove Eddymeter's SNMP access:

```sh
uci -q delete snmpd.eddymeter
uci -q delete snmpd.eddymeter_v2c
uci -q delete snmpd.eddymeter_view
uci -q delete snmpd.eddymeter_access
uci -q delete snmpd.eddymeter_v3
uci commit snmpd
/etc/init.d/snmpd restart
```

If nothing else uses SNMP, also run `/etc/init.d/snmpd disable` and
`/etc/init.d/snmpd stop`.

## Known quirks

- **One interface per flow:** softflowd puts the same interface index in the
  input and output interface of every flow, so direction has to come from
  addresses (see [Direction from addresses](#direction-from-addresses)).
  softflowd also sends an IPFIX `flowDirection` field, but it only tells the
  two halves of a conversation apart, not inbound from outbound.
- **Router traffic:** only the address Eddymeter receives exports from
  counts as the router's own. If Eddymeter reaches the router over its WAN,
  that's the WAN address, and LAN hosts' DNS queries to the router's LAN
  address count as **internal**. If the exports cross NAT on the way (an
  upstream modem or carrier-grade NAT), no traffic counts as router traffic.
- **Public addresses inside:** public IPv6 addresses from a delegated
  prefix, or a public IPv4 block routed to your LAN, count as external until
  you add them as a subnet label with **Internal network** checked; until
  then their internet traffic shows as transit (see
  [Direction from addresses](#direction-from-addresses)). The router's
  health card suggests public IPv6 LAN prefixes; public IPv4 blocks you add
  yourself.
- **Interface index changes:** Linux gives a device a new index whenever the
  device is created again, for example when network configuration changes
  rebuild the LAN bridge. softflowd keeps the index it was started with, so
  its flows no longer match the name SNMP reports. Paste the setup commands
  again to pick up the new index.
- **No NAT fields:** softflowd sees packets only on `br-lan`, before NAT, so
  its records carry no post-NAT addresses or ports.
- **Sampling in the example section:** the package's own section in
  `/etc/config/softflowd` is off by default and sets `sampling_rate '100'`,
  which makes softflowd count one packet in 100. Eddymeter's section doesn't
  sample. If you enabled the example section and pointed it at Eddymeter
  yourself, disable it, or Eddymeter receives every flow twice.
- **Report delay:** softflowd checks for flows to report about once a minute,
  so with `maxlife=60` a flow reaches Eddymeter one to two minutes after it
  starts.
- **Flow table size:** softflowd tracks up to 8192 flows at once by default.
  Beyond that it reports the least recently active flows early, so nothing is
  lost, but a busy router sends more records. Raise the limit with
  `uci set softflowd.eddymeter.max_flows='32768'` (about 800 KB of memory per
  8192 flows), then `uci commit softflowd` and
  `/etc/init.d/softflowd restart`.
- **SNMPv3 protocols:** net-snmp 5.9 accepts MD5, SHA, and SHA-224 to
  SHA-512 for authentication, and AES (128-bit) or DES for privacy; there is
  no AES-192 or AES-256. Keys shorter than 8 characters make the init script
  skip the user, and keys can't contain double quotes or backslashes.

## Sources

The flow and SNMPv2c commands were **tested in a virtual machine on OpenWrt
25.12.6**: pasting the flow commands twice leaves one softflowd instance and
one target, records carry `br-lan`'s interface index (matching SNMP's), and
with **Direction from → Addresses** downloads and uploads are counted once
each, with the LAN host as the internal host. The SNMPv3 commands and
OpenWrt 24.10 follow the documentation below and are untested. It follows:

- OpenWrt's softflowd package: its
  [configuration file](https://github.com/openwrt/packages/blob/openwrt-25.12/net/softflowd/files/softflowd.config)
  and [init script](https://github.com/openwrt/packages/blob/openwrt-25.12/net/softflowd/files/softflowd.init)
  (OpenWrt 25.12; identical on the
  [24.10 branch](https://github.com/openwrt/packages/tree/openwrt-24.10/net/softflowd)),
  packaging softflowd 1.1.0
- The [softflowd(8)](https://github.com/irino/softflowd/blob/softflowd-v1.1.0/softflowd.8)
  and [softflowctl(8)](https://github.com/irino/softflowd/blob/softflowd-v1.1.0/softflowctl.8)
  manual pages, and softflowd's
  [ChangeLog](https://github.com/irino/softflowd/blob/softflowd-v1.1.0/ChangeLog)
  on the manual interface index (softflowd 1.1.0)
- OpenWrt's net-snmp package: its
  [configuration file](https://github.com/openwrt/packages/blob/openwrt-25.12/net/net-snmp/files/snmpd.conf),
  [init script](https://github.com/openwrt/packages/blob/openwrt-25.12/net/net-snmp/files/snmpd.init),
  and [Makefile](https://github.com/openwrt/packages/blob/openwrt-25.12/net/net-snmp/Makefile)
  with the `snmpd-ssl` variant for SNMPv3 (OpenWrt 24.10 and 25.12, net-snmp
  5.9.4)
- net-snmp's [snmpd.conf(5)](https://github.com/net-snmp/net-snmp/blob/v5.9.4/man/snmpd.conf.5.def)
  on `com2sec`, `createUser`, and `rouser` (net-snmp 5.9.4)
- OpenWrt's wiki:
  [apk package manager](https://openwrt.org/docs/guide-user/additional-software/apk) and
  [opkg package manager](https://openwrt.org/docs/guide-user/additional-software/opkg),
  [OpenWrt 25.12.0 release notes](https://openwrt.org/releases/25.12/notes-25.12.0)
  (the switch from opkg to apk),
  [Flow offloading](https://openwrt.org/docs/guide-user/perf_and_log/flow_offloading),
  [Firewall configuration](https://openwrt.org/docs/guide-user/firewall/firewall_configuration),
  [Network scripts](https://openwrt.org/docs/guide-developer/network-scripting)
  (`network_get_device`), and
  [The UCI system](https://openwrt.org/docs/guide-user/base-system/uci)
- The Linux kernel's
  [Netfilter flowtable documentation](https://www.kernel.org/doc/html/v6.12/networking/nf_flowtable.html),
  which OpenWrt's flow offloading page refers to (Linux 6.12, the kernel of
  OpenWrt 25.12)

If it doesn't work on your router, please
[report a device guide problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml).
