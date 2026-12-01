# Ubiquiti EdgeRouter (EdgeOS)

EdgeRouters export **flow accounting** as NetFlow v5, NetFlow v9, or IPFIX.
This guide sets up IPFIX, which EdgeOS has offered since 1.4.0, and
read-only SNMP. It covers **EdgeOS 2.0** (up to 2.0.9-hotfix.7) and
**EdgeOS 3.0** (up to 3.0.1, the newest release as of this writing).

This guide is **based on Ubiquiti's documentation and untested**: nobody has
run it on an EdgeRouter yet. If something doesn't work, please
[report a device guide problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml)
with your model and EdgeOS version.

UniFi gateways run different software and aren't covered here.

EdgeOS records each packet as it enters the router, before it's routed, so
its records have no reliable output interface and Eddymeter can't tell
inbound from outbound traffic by interface. This guide relies on Eddymeter
deriving each flow's direction from its addresses instead: once the router
is approved, set **Direction from** to **Addresses** on its **Interfaces**
tab. See [Direction from addresses](#direction-from-addresses).

## Before you start: flow accounting slows the router

Flow accounting runs on the router's CPU, so it costs throughput:

- **Hardware offload stops for forwarded traffic.** Ubiquiti's release
  notes for EdgeOS 1.7.0 say that when NetFlow (`system flow-accounting`) is
  configured, "offload is disabled completely", and the notes for 2.0.3 say
  that "transit packets will automatically bypass offloading if netflow or
  qos or suspend are configured". The *Hardware Offloading* article lists
  NetFlow as unable to use offload on both the Cavium models (EdgeRouter
  Lite, 4, 6P, 12, Pro, Infinity) and the MediaTek models (the EdgeRouter X
  family).
- **How much it costs depends on the model.** Ubiquiti publishes no figures
  for flow accounting itself. For offload in general, its *Hardware
  Offloading* article gives an EdgeRouter Lite as an example: about
  300 Mbps without offload and about 950 Mbps with it. EdgeOS 2.0.9 made
  "QoS/NetFlow" scenarios about 10% faster than 2.0.8.

If the router's internet connection is faster than it can route without
offload, expect lower speeds while flow accounting is on. The
[Undo](#undo) section turns it off again.

## Setup

The fastest way is Eddymeter's built-in guide: open
**Devices → Add a device** and choose **Ubiquiti EdgeRouter (EdgeOS)** (or,
for a router that is already sending flows, set its device type on its
**SNMP & setup** tab). It writes these commands with your server's address
and port filled in.

Log in to the router over SSH (or open the CLI in its web interface), change
`eth0` and `eth1` to the router's own interfaces as described in
[Which interfaces to list](#which-interfaces-to-list), and paste the commands.
Replace `192.0.2.2` with your Eddymeter server's IPv4 address if you copy
them from this page:

```edgeos
configure
set system flow-accounting interface eth0
set system flow-accounting interface eth1
set system flow-accounting ingress-capture post-dnat
set system flow-accounting disable-memory-table
set system flow-accounting netflow version 10
set system flow-accounting netflow server 192.0.2.2 port 2055
set system flow-accounting netflow timeout expiry-interval 60
set system flow-accounting netflow timeout flow-generic 60
set system flow-accounting netflow timeout icmp 60
set system flow-accounting netflow timeout max-active-life 60
set system flow-accounting netflow timeout tcp-fin 10
set system flow-accounting netflow timeout tcp-generic 60
set system flow-accounting netflow timeout tcp-rst 10
set system flow-accounting netflow timeout udp 60
commit
save
exit
```

If `commit` reports an error, nothing has changed: fix the line it names, or
type `exit discard` to leave configuration mode without the changes.

Why these settings?

- **`netflow version 10`** is IPFIX. EdgeOS also offers `9` (NetFlow v9) and
  `5` (NetFlow v5, its default); Eddymeter decodes all three.
- **`netflow server 192.0.2.2 port 2055`**: EdgeOS keeps one entry per
  collector address, with one port. Pasting the commands again, or again
  with another of Eddymeter's ports, replaces the port rather than adding a
  second entry, so the router never sends Eddymeter each flow twice.
  Entries for other collectors are left alone.
- **`ingress-capture post-dnat`** captures packets after destination NAT
  (the default is `pre-dnat`, before it), so traffic to a port forward shows
  the internal host it's forwarded to rather than the router's public
  address. Outgoing traffic is captured as it enters the router from the
  LAN, before source NAT, so it shows the internal host too. Replies to
  outgoing connections should also show the internal host: Linux, which
  EdgeOS runs on, restores their internal destination address at the same
  point as destination NAT. Ubiquiti's documentation doesn't say so
  outright, though; see [Known quirks](#known-quirks).
- **`disable-memory-table`** stops EdgeOS from also keeping every flow in
  memory for `show flow-accounting`, which Ubiquiti staff recommend to lower
  CPU load. Eddymeter doesn't need the table.
- **The timeouts**, in seconds, are the values from Ubiquiti's own NetFlow
  example. `max-active-life 60` reports long connections every minute, so
  charts stay close to real time; idle flows end after a minute, and TCP
  flows ten seconds after they close. Ubiquiti doesn't document the
  defaults, except that they "hold onto flows a long time".
- **No sampling.** Flow accounting counts every packet by default, which
  gives exact totals. Ubiquiti staff suggest adding a sampling rate under
  `system flow-accounting netflow` only if the flow daemon (`uacctd`) can't
  keep up.

The version, `ingress-capture`, `disable-memory-table`, the timeouts, and the
interface list apply to every collector the router sends to. If another
collector needs NetFlow v9, use `version 9` instead: Eddymeter reads it too.

### Which interfaces to list

EdgeOS captures flows only on the interfaces listed with
`set system flow-accounting interface`, and only as packets **enter** them.
Every forwarded packet enters the router exactly once, so listing every
interface that routes traffic counts each packet once:

- **The WAN interface.** For a PPPoE connection that's `pppoe0` (or the
  number you gave it), not the Ethernet port underneath.
- **Each LAN interface**: `eth1` and so on, `switch0` on an EdgeRouter X
  whose LAN ports form a switch (not the switch's member ports), and each
  VLAN interface, such as `eth1.10`.
- Leave out interfaces you don't want to see, such as a management port.

Add one `set system flow-accounting interface` line per interface; to stop
capturing on one, run `delete system flow-accounting interface <name>` in
configuration mode, then `commit` and `save`.

**Don't turn on egress capture** (`set system flow-accounting netflow
enable-egress`). It starts a second capture as packets leave each listed
interface, with its own engine ID, so every forwarded packet would be
reported twice. The setting applies to every collector, so if another
collector already uses it, Eddymeter receives both copies too, and its
device health card reports conversations counted twice.

### Direction from addresses

Eddymeter normally tells outbound from inbound traffic by the roles of each
flow's input and output interfaces (see [Interfaces and roles](../interfaces.md)).
EdgeOS captures a packet as it enters an interface, before the router has
decided where to send it, so the record can't name the interface it leaves
by. Ubiquiti doesn't document what EdgeOS puts in the output interface
field; exporters that capture this way report `0` or a placeholder, which
interface roles can't use.

Once the router is approved, open its **Interfaces** tab (admins only) and
set **Direction from** to **Addresses**. (If you set the router's device
type to **Ubiquiti EdgeRouter (EdgeOS)** on its **SNMP & setup** tab first,
the **Interfaces** tab suggests the switch.) Eddymeter then checks whether
each flow's addresses are internal: private, link-local, loopback,
multicast, and broadcast addresses, and [subnet labels](../subnet-labels.md)
marked **Internal network** (see
[Direction from addresses](../interfaces.md#direction-from-addresses)).

- A flow from an internal host to an external address is **outbound**, the
  reverse is **inbound**, and the internal host is the LAN host either way.
  With every routed interface listed and `ingress-capture post-dnat`, each
  forwarded packet is recorded once, and port-forwarded packets carry the
  internal host's address; replies to outgoing connections should too (see
  [Known quirks](#known-quirks)).
- A flow to or from the address Eddymeter receives the router's exports
  from is **router**. Traffic to the router's other addresses is classified
  like any other address: a private one is internal, a public one external.
- Interface roles no longer matter, except **Ignore**: set a tunnel or other
  interface you want to leave out to **Ignore**. The device's health no
  longer asks for a WAN interface.

If your internal networks use public addresses, add them as subnet labels
with **Internal network** checked.

## Check

Check the settings:

```edgeos
configure
show system flow-accounting
exit
```

The output should list your interfaces, `ingress-capture post-dnat`, and a
`netflow` section with `version 10` and a `server` entry with this server's
address and port. To see the exports leave the router, run
`sudo tcpdump -n -i eth0 udp port 2055` (with the interface that reaches
Eddymeter and the port you chose) and press Ctrl+C after a few packets.

Within a minute, the router appears on Eddymeter's **Devices** page as
**Waiting for approval**. Approve it, name it, and set **Direction from**
to **Addresses** on its **Interfaces** tab.

## Undo

To stop sending flows to Eddymeter, delete its collector entry. Other
collectors and the rest of the flow accounting settings (the version,
timeouts, and interfaces) stay as they are:

```edgeos
configure
delete system flow-accounting netflow server 192.0.2.2
commit
save
exit
```

If Eddymeter was the only collector, turn flow accounting off completely
instead, which also lets hardware offload work again. Ubiquiti doesn't
document whether EdgeOS commits `netflow` settings with no server left; if
`commit` reports an error after deleting the last one, type `exit discard`
and use these commands:

```edgeos
configure
delete system flow-accounting
commit
save
exit
```

## SNMP (optional)

Turning on read-only SNMP lets Eddymeter read interface names, descriptions,
and speeds instead of showing interface numbers (see
[SNMP polling](../snmp.md)). Once the router is approved, open it on the
**Devices** page and fill in **SNMP**: Eddymeter then writes these commands
with your values filled in. If you copy them from this page, replace
`192.0.2.2` and the `CHANGE-ME-*` placeholders first. Communities, user
names, and keys may use printable ASCII characters other than spaces,
quotes, and backslashes.

**SNMP v2c, limited to Eddymeter's address** (recommended on EdgeOS; see
the SNMPv3 caveat below):

```edgeos
configure
set service snmp community 'CHANGE-ME-COMMUNITY' authorization ro
set service snmp community 'CHANGE-ME-COMMUNITY' client 192.0.2.2
commit
save
exit
```

`authorization ro` makes the community read-only, and `client` answers it
only from Eddymeter's address. Use the server's IPv4 address: Ubiquiti
doesn't document whether `client` takes an IPv6 address. Don't use `public`, the community name
EdgeOS's web interface suggests. SNMP v2c sends the community in clear
text, so use it only on a network you trust.

**SNMPv3**, with SHA authentication and AES encryption (keys must be at
least 8 characters; set the same values in Eddymeter):

```edgeos
configure
set service snmp v3 view 'eddymeter' oid 1
set service snmp v3 group 'eddymeter' view 'eddymeter'
set service snmp v3 group 'eddymeter' mode ro
set service snmp v3 group 'eddymeter' seclevel priv
set service snmp v3 user 'eddymeter' auth type sha
set service snmp v3 user 'eddymeter' auth plaintext-key 'CHANGE-ME-AUTH-KEY'
set service snmp v3 user 'eddymeter' privacy type aes
set service snmp v3 user 'eddymeter' privacy plaintext-key 'CHANGE-ME-PRIVACY-KEY'
set service snmp v3 user 'eddymeter' group 'eddymeter'
set service snmp v3 user 'eddymeter' mode ro
commit
save
exit
```

SNMPv3 has two catches on EdgeOS:

- **It may not survive a reboot.** On EdgeOS 2.0.8 and later, Ubiquiti staff
  confirmed that SNMPv3 settings can be lost when the router restarts (a
  `chown: unknown user snmp` error), and no release note up to 3.0.1 says
  it's fixed. If you use SNMPv3, reboot once and check that
  `show service snmp` still lists the user; if it doesn't, use v2c.
- **It can't be limited to an address.** EdgeOS has no setting that limits
  an SNMPv3 user to Eddymeter's address, so the keys are its only
  protection. Make sure the router's firewall drops SNMP (UDP port 161)
  from the internet and other untrusted networks.

The user, and a group and view of the same name, read the whole MIB tree
(`oid 1`) without write access. On commit, EdgeOS replaces the plain-text keys with encrypted
ones. The helper writes SHA or MD5 authentication and AES or DES encryption,
the protocols EdgeOS's documentation covers.

Pasting either set of commands again changes nothing: each `set` replaces a
value rather than adding one.

### Check or remove SNMP

Check the SNMP settings:

```edgeos
configure
show service snmp
exit
```

To remove Eddymeter's SNMP access, delete its community:

```edgeos
configure
delete service snmp community 'CHANGE-ME-COMMUNITY'
commit
save
exit
```

or its SNMPv3 user, group, and view:

```edgeos
configure
delete service snmp v3 user 'eddymeter'
delete service snmp v3 group 'eddymeter'
delete service snmp v3 view 'eddymeter'
commit
save
exit
```

If nothing else uses SNMP, `delete service snmp` turns it off.

## Known quirks

- **IPv4 only.** Ubiquiti staff have said flow accounting exports IPv4
  traffic only, and no later release note adds IPv6. IPv6 traffic through
  the router doesn't appear in Eddymeter. Send exports to the server's IPv4
  address too: Ubiquiti doesn't document an IPv6 collector address.
- **Interface numbers change.** EdgeOS reports interfaces by their Linux
  index, which is never reused: when a PPPoE, L2TP, or other dynamic
  interface reconnects, it comes back with a new number. Eddymeter then
  shows a new interface; with direction from addresses it needs no role
  (unless it should be **Ignore**), and SNMP names it automatically, which
  is one more reason to turn it on.
- **Only listed interfaces.** Traffic entering an interface that isn't
  listed isn't reported at all, so a new VLAN needs its own
  `set system flow-accounting interface` line.
- **No usable output interface.** Records are captured as packets enter
  the router, before routing, so their output interface doesn't say where
  the packet went. That's why this guide derives direction from addresses
  (see [Direction from addresses](#direction-from-addresses)).
- **Replies after NAT.** Ubiquiti documents only that `post-dnat` captures
  after destination NAT, not outright that replies to outgoing connections
  then carry the internal host's address. If they don't, downloads show up
  as **transit** to the router's public address rather than **inbound** to
  a LAN host, or, behind an upstream modem or router, as **inbound** to the
  router's own private WAN address. If you see either, please
  [report it](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml)
  with your model and EdgeOS version.
- **The router's own traffic.** Packets the router itself sends enter no
  interface, so they aren't recorded. Ubiquiti doesn't document whether
  packets addressed to the router are; if they are, those to its public
  address count as **transit** unless that's the address Eddymeter receives
  exports from.
- **Behind another router.** If the EdgeRouter's WAN is on a private
  network, such as behind an ISP modem, traffic between your LAN and that
  network counts as **internal**. To count it as internet traffic, add the
  upstream network as a [subnet label](../subnet-labels.md) with
  **Internal network** cleared.
- **Hardware NAT on the EdgeRouter X.** In 2016, Ubiquiti staff said NetFlow
  doesn't see packets that hardware NAT offloads; EdgeOS 2.0.3 made transit
  packets bypass offload whenever NetFlow is configured. On older firmware,
  turn hardware NAT off or flows go missing.
- **Templates and sampling fields.** Ubiquiti doesn't document how often
  IPFIX templates are resent or whether exports carry a sampling rate.
  Eddymeter holds data that arrives before its template for up to two
  minutes, and the guide doesn't sample.
- **`show flow-accounting` is empty.** With `disable-memory-table`, the
  router's own flow table is off; check the configuration and the exports
  as in [Check](#check) instead.
- **A faster exporter.** EdgeOS 1.10.0 added an alternative,
  `system flow-accounting-ipt`, which Ubiquiti says reaches about 25% more
  throughput. Its settings aren't documented, so this guide doesn't use it.

## Sources

This guide is **based on Ubiquiti's documentation and untested**. It covers
EdgeOS 2.0 (to 2.0.9-hotfix.7) and 3.0 (to 3.0.1); the 3.0.0 and 3.0.1
release notes change nothing about flow accounting or SNMP. Ubiquiti has
no help article for EdgeRouter flow accounting, so the flow settings come
from its UNMS NetFlow article, its release notes, and answers by Ubiquiti
staff on its community forum (mostly written for EdgeOS 1.x, whose
flow-accounting commands 2.0 and 3.0 keep).

Ubiquiti help articles:

- [UNMS NetFlow](https://web.archive.org/web/20190821074235/https://help.ubnt.com/hc/en-us/articles/360008732414-UNMS-NetFlow)
  (archived copy from 2019; the EdgeRouter commands and timeouts), now
  [UISP NetFlow](https://help.uisp.com/hc/en-us/articles/22590965913239-UISP-NetFlow)
- [EdgeRouter - Hardware Offloading](https://help.uisp.com/hc/en-us/articles/22591077433879)
  (latest firmware)
- [EdgeRouter - SNMP](https://help.uisp.com/hc/en-us/articles/22591218878743-EdgeRouter-SNMP)
  (latest firmware)

EdgeOS release notes:

- [1.2.0](https://community.ui.com/releases/03a3f924-3ae2-4230-8e8b-cec7b955aea1):
  `ingress-capture`
- [1.4.0](https://community.ui.com/releases/bf6061c3-52ea-4d61-a900-ec70867e19c7):
  IPFIX (version 10)
- [1.5.0](https://community.ui.com/releases/ee79e1e3-7bd9-4d33-99bc-f87f8ecb3b14):
  SNMPv3
- [1.7.0](https://community.ui.com/releases/3bb07261-cff4-4d2e-832b-6cdf6f826e4f):
  NetFlow disables offload
- [1.10.0](https://community.ui.com/releases/5433d795-9553-46bc-8607-2415bcfa820d):
  `flow-accounting-ipt`
- [2.0.3](https://community.ui.com/releases/e8badd28-a112-4269-9fb6-ffe3fc0e1643):
  transit packets bypass offload with NetFlow
- [2.0.9](https://community.ui.com/releases/d75f346d-d734-4026-97a8-7b2d5cc4e079):
  QoS/NetFlow performance
- [2.0.9-hotfix.7](https://community.ui.com/releases/2693d34c-f878-45d3-90af-32da2b4895a2),
  [3.0.0](https://community.ui.com/releases/33ee3852-b5db-453e-ad14-430bc218c02f),
  and [3.0.1](https://community.ui.com/releases/EdgeRouter-3-0-1/7fe6b39d-baea-4ce6-87a0-5dcdc9538c3a)

Answers by Ubiquiti staff on the community forum:

- [NetFlow versions, including 10 for IPFIX](https://community.ui.com/questions/23d7c697-dfd8-43e3-be4b-c0e66a3019b9)
- [Ingress-only capture by default, and `enable-egress`](https://community.ui.com/questions/76f3a152-3f01-4e68-aa32-58c988c2b77e)
- [One ingress and one egress capture per collector](https://community.ui.com/questions/c7164cfb-a6ae-4405-9098-345a25d9f59b)
- [Flow accounting is IPv4 only](https://community.ui.com/questions/07e25218-131a-48e1-bf9a-b481cb309eb5)
- [Interface numbers change on reconnect](https://community.ui.com/questions/a441d999-d85f-47c9-9c85-4fb6ae719220)
- [`disable-memory-table` lowers CPU load](https://community.ui.com/questions/32ab0863-2455-4025-acf4-b2f589197510)
- [A sampling rate if `uacctd` is overwhelmed](https://community.ui.com/questions/c1197afb-f0f6-474f-b15f-3a5742bc183b)
- [NetFlow and hardware NAT on the EdgeRouter X](https://community.ui.com/questions/ae081159-65fc-4d8a-a5c5-2ccb19686364)
- [SNMPv3 commands](https://community.ui.com/questions/SNMP-wiped-after-1-8-5-upgrade/5f3dd517-2722-4f4f-868f-89fe591564ad)
- [SNMPv3 settings lost on reboot on 2.0.8 and later](https://community.ui.com/questions/SNMP-v3-issues-in-2-0-8/71cdab0b-d008-412a-a6c4-5dcefe4c5b4a)
- [Checking SNMP](https://community.ui.com/questions/snmpstatus-Timeout/c391274e-75da-4fe2-a939-3143246fa5d7)
