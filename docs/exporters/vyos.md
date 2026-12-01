# VyOS

This guide sets up **flow accounting** on VyOS's **rolling release** to send
**IPFIX** (NetFlow version 10) to Eddymeter, and turns on read-only SNMP so
Eddymeter can name the router's interfaces. It was tested in a virtual
machine on VyOS rolling 2026.12.01. VyOS 1.4 (Sagitta, LTS) and 1.5
(Circinus) use different flow-accounting commands; see
[Other VyOS versions](#other-vyos-versions).

The commands capture traffic on the router's **LAN-side interfaces only**,
and Eddymeter derives each flow's direction from its addresses; see
[Direction from addresses](#direction-from-addresses).

## Quick setup (IPFIX)

The fastest way to configure a router is Eddymeter's built-in guide: open
**Devices → Add a device** and choose **VyOS** (or, for a router that is
already sending flows, set its device type on its **SNMP & setup** tab) to
get commands with your server's IP address and port filled in.

Or paste these commands into the router's shell (SSH or console), replacing
`192.0.2.2` with your Eddymeter server's IP address and `eth1` with your
LAN interfaces (see [Which interfaces](#which-interfaces)). The commands
start in operational mode: they enter configuration mode, commit, save, and
leave it again.

```vyos
configure
set system flow-accounting netflow interface eth1
set system flow-accounting enable-egress
set system flow-accounting netflow version 10
set system flow-accounting netflow active-timeout 60
set system flow-accounting netflow server 192.0.2.2 port 2055
commit
save
exit
```

Why these settings?

- **`netflow interface eth1`** lists the interfaces whose traffic is
  recorded. List **every internal interface with hosts on it**, one line
  each: each LAN port, bridge (such as `br0`), and VLAN (such as
  `eth1.10`). **Never list the WAN** (such as `eth0` or `pppoe0`). VyOS has
  no "all interfaces" option.
- **`enable-egress`** also records traffic as it leaves those interfaces,
  which is how downloads are recorded (see below).
- **`netflow version 10`** is IPFIX, which carries IPv4 and IPv6. VyOS's
  default is NetFlow v9 (also fine); v5 carries IPv4 only.
- **`active-timeout 60`** reports a long connection every minute. VyOS's
  default is 1800 seconds (30 minutes), so a long download would show up
  late and all at once. The inactive timeout keeps its default, 15 seconds.
- **`server 192.0.2.2 port 2055`**: VyOS keeps one entry per collector
  address, so pasting the commands again, even with another of Eddymeter's
  ports, replaces the port rather than adding a second target. Collectors
  at other addresses are left alone. VyOS accepts collector ports from 1025
  to 65535.

There's no sampling: every packet is counted. If flow accounting uses too
much CPU on a busy router, add
`set system flow-accounting netflow sampling-rate <N>` to count one packet
in *N*, or use [sFlow](sflow.md) with `system sflow` instead.

### Which interfaces

VyOS's rolling release records a packet in two places on each listed
interface:

- **Entering it** (ingress), at the very start of the router's packet
  path: before routing, connection tracking, and NAT. These records have
  output interface **65535**, as the router hasn't chosen one yet.
- **Leaving it** (egress, with `enable-egress`), at the very end: after
  routing and NAT. These records carry both the input and the output
  interface.

On the WAN, inbound traffic is recorded before NAT is undone, so its
destination is the router's public address and the internal host is lost.
On the LAN side, both directions carry internal hosts' own addresses:

- an **upload** (LAN to internet) is recorded once, entering the LAN
  interface, with the internal host as its source;
- a **download** (internet to LAN) is recorded once, leaving the LAN
  interface, after NAT is undone, with the internal host as its
  destination.

So with only the LAN-side interfaces listed, each internet connection is
counted once. What isn't recorded: traffic the router itself exchanges with
the internet (its DNS forwarder's upstream queries, updates, VPN tunnels it
terminates on the WAN). Traffic from LAN hosts to the router itself, such as
DNS queries to its LAN address, is recorded entering the LAN.

Traffic between two listed interfaces, such as between two VLANs, is
recorded entering one and leaving the other, so it counts twice.
Eddymeter's [counting checks](../devices.md#counting-checks) warn about
this if there's enough of it. To avoid it, leave out an interface whose
traffic goes mostly to the other internal networks rather than to the
internet.

### Direction from addresses

Eddymeter normally tells outbound from inbound traffic by the roles of each
flow's input and output interfaces (see [Interfaces and roles](../interfaces.md)).
VyOS's ingress records have output interface 65535, so interface roles
can't classify them. With **Direction from** set to **Addresses** on the
router's **Interfaces** tab, Eddymeter instead checks whether each flow's
addresses are internal: private, link-local, loopback, multicast, and
broadcast addresses, and [subnet labels](../subnet-labels.md) marked
**Internal network** (see
[Direction from addresses](../interfaces.md#direction-from-addresses)). A
flow from an internal host to an external address is **outbound**, the
reverse is **inbound**, and a flow to or from the address the router exports
from is **router**. Traffic to the router's other addresses, such as a
VLAN's gateway address, counts as **internal**.

If your internal networks use public addresses, add them as subnet labels
with **Internal network** checked.

### Verify and approve

Check the router's settings and the exporter's statistics with:

```vyos
show configuration commands | match flow-accounting
cat /proc/net/stat/ipt_netflow
```

The first command lists your LAN interfaces, `enable-egress`, and the
`netflow server` line. The second shows the exporter's statistics,
including `Protocol version 10`, `Timeouts: active 60s`, and a `sock` line
with your Eddymeter server's address and port.

VyOS resends its IPFIX templates every 20 packets, so within seconds of
traffic the router appears on Eddymeter's **Devices** page under **Waiting
for approval**. Approve it and name it, then open its **Interfaces** tab
(admins only) and set **Direction from** to **Addresses**; the tab suggests
it once the device's type is **VyOS**. Never mark interface 65535
**Ignore** (it isn't a real interface; see [Known quirks](#known-quirks)).

### Stop exporting

To stop sending flows to Eddymeter and keep exporting to any other
collectors:

```vyos
configure
delete system flow-accounting netflow server 192.0.2.2
commit
save
exit
```

If Eddymeter is the router's only collector, VyOS refuses that commit
("You need to configure at least one NetFlow server!"), and `exit` refuses
to leave configuration mode. Turn flow accounting off altogether instead:

```none
delete system flow-accounting
commit
save
exit
```

## SNMP (optional)

Turning on read-only SNMP lets Eddymeter read interface names, descriptions,
and speeds instead of you typing them in (see [SNMP polling](../snmp.md)).
The SNMPv3 commands (authPriv with SHA and AES) were tested in the same
virtual machine; the SNMPv2c commands follow the rolling release's CLI
definitions.

The **SNMP** tab on a VyOS device's page writes these commands with your
values filled in. If you paste them by hand, replace `192.0.2.2` and the
`CHANGE-ME-*` placeholders first. The first `delete` line reports that
there's nothing to delete the first time; that's expected, and it lets you
paste the commands again to change the values.

**Option A: SNMPv3 (recommended)** — SHA authentication and AES encryption
(keys of at least 8 characters; enter the same values in Eddymeter, with
the **authPriv** security level):

```vyos
configure
set service snmp v3 engineid '000000000123456789abcdef'
set service snmp v3 view eddymeter oid 1
set service snmp v3 group eddymeter mode ro
set service snmp v3 group eddymeter seclevel priv
set service snmp v3 group eddymeter view eddymeter
delete service snmp v3 user 'eddymeter'
set service snmp v3 user 'eddymeter' auth type sha
set service snmp v3 user 'eddymeter' auth plaintext-password 'CHANGE-ME-AUTH-KEY'
set service snmp v3 user 'eddymeter' privacy type aes
set service snmp v3 user 'eddymeter' privacy plaintext-password 'CHANGE-ME-PRIVACY-KEY'
set service snmp v3 user 'eddymeter' group eddymeter
set service snmp v3 user 'eddymeter' mode ro
commit
save
exit
```

- VyOS offers SHA (SHA-1) or MD5 authentication and AES (128-bit) or DES
  encryption, and requires both authentication and encryption for every
  SNMPv3 user.
- **Engine ID:** VyOS requires an SNMPv3 engine ID, hashes the users' keys
  with it, and doesn't make one up. An engine ID should be unique to each
  router, so the commands on a device's SNMP tab set one derived from the
  Eddymeter device: eight zeros and 16 hex digits, in the form of VyOS's own
  example. The same router always gets the same engine ID, so pasting its
  commands again doesn't change it. If you paste the commands above by
  hand, replace `0123456789abcdef` with 16 hex digits of your own (for
  example from `openssl rand -hex 8`), different for each router.
- If the router already has an engine ID for other SNMPv3 users
  (`show configuration commands | match engineid`), leave the `engineid`
  line out: changing the engine ID invalidates their keys.
- VyOS can't restrict an SNMPv3 user to an address, so the keys are what
  protects it. To restrict SNMP by address as well, use SNMP v2c with
  `network` (below), or a firewall rule for UDP port 161.

**Option B: SNMP v2c** — simpler, but the community travels in clear text.
VyOS accepts communities of up to 100 letters, digits, and `-` `_` `!` `@`
`*` `#`:

```vyos
configure
delete service snmp community 'CHANGE-ME-COMMUNITY'
set service snmp community 'CHANGE-ME-COMMUNITY' authorization ro
set service snmp community 'CHANGE-ME-COMMUNITY' network 192.0.2.2/32
commit
save
exit
```

The commands restrict the community with `network`, not `client`: a
community without a `network` answers requests from any address (VyOS's
default is `0.0.0.0/0` and `::/0`), even if it lists clients. VyOS has no
default community, so there's nothing else to lock down.

### Verify or remove SNMP

Check the SNMP settings:

```vyos
show configuration commands | match snmp
```

After the commit, VyOS replaces each `plaintext-password` with an
`encrypted-password`. By default the router answers SNMP on all its
addresses; poll the address Eddymeter sends flows from, or enter another in
the **Address** field of the device's SNMP settings.

To remove Eddymeter's SNMP access later:

For SNMPv3 (the engine ID stays):

```vyos
configure
delete service snmp v3 user 'eddymeter'
delete service snmp v3 group eddymeter
delete service snmp v3 view eddymeter
commit
save
exit
```

For SNMP v2c:

```vyos
configure
delete service snmp community 'CHANGE-ME-COMMUNITY'
commit
save
exit
```

If nothing else uses SNMP, `delete service snmp` turns it off.

## Other VyOS versions

### VyOS 1.4 and 1.5

VyOS 1.4 (Sagitta, LTS) and 1.5 (Circinus) record flows with pmacct and
use other commands; the rolling commands above fail there. These
equivalent commands follow the same design (LAN-side interfaces only, with
`enable-egress`). They come from the 1.4 and 1.5 documentation and CLI
definitions and are **untested**; Eddymeter's guide doesn't write them:

```none
configure
set system flow-accounting interface eth1
set system flow-accounting enable-egress
set system flow-accounting disable-imt
set system flow-accounting netflow version 10
set system flow-accounting netflow timeout max-active-life 60
set system flow-accounting netflow server 192.0.2.2 port 2055
commit
save
exit
```

- As on the rolling release, list every LAN-side interface and never the
  WAN.
- 1.4 and 1.5 record ingress packets at the start of the packet path,
  before NAT, with output interface **0**, and egress packets as they are
  forwarded, after destination NAT is undone, with both interfaces. On the
  LAN side, uploads and downloads are each recorded once, with the internal
  host's address. Set **Direction from** to **Addresses** on the router's
  **Interfaces** tab, as above.
- Unlike the rolling release, egress records cover forwarded traffic only,
  so traffic the router itself sends to LAN hosts isn't recorded.
- **`disable-imt`** turns off pmacct's in-memory flow table, which VyOS's
  documentation says to disable in production because it can overload the
  CPU.
- **`max-active-life 60`** reports long connections every minute; the
  default is 604800 seconds (a week).
- To stop exporting, `delete system flow-accounting netflow server 192.0.2.2`
  (or `delete system flow-accounting` if it's the only collector), then
  `commit`, `save`, and `exit`. The SNMP commands are the same.

| VyOS 1.4 and 1.5 | Rolling |
|---|---|
| `system flow-accounting interface <name>` | `system flow-accounting netflow interface <name>` |
| `netflow timeout max-active-life` (default a week) | `netflow active-timeout` (default 1800 seconds) |
| `netflow timeout` for each protocol | `netflow inactive-timeout` (default 15 seconds) |
| `disable-imt` (in-memory table) | gone: there is no in-memory table |
| `netflow source-address` | per collector: `netflow server <address> source-address` or `source-interface` |
| sFlow under `system flow-accounting sflow` or `system sflow` | `system sflow` only |
| ingress records: output interface `0` | ingress records: output interface `65535` |

### VyOS 1.3

VyOS 1.3 (Equuleus) documents the same flow-accounting commands as 1.4 and
1.5 (it calls `netflow source-address` `netflow source-ip`), so the 1.4 and
1.5 commands should work there, but this guide doesn't cover it. Older
versions aren't covered either.

## Known quirks

<details>
<summary>Technical notes: interface indexes, NAT, templates, and sampling</summary>

- **Output interface 65535:** Records of traffic entering a listed
  interface have output interface `65535`, because VyOS records them before
  routing (in nftables' raw prerouting chain). Eddymeter lists 65535 on the
  device's **Interfaces** tab like a real interface, with no SNMP name, and
  may suggest a role for it. With direction from addresses, its role
  doesn't matter unless it is **Ignore**, which would drop every upload, so
  never mark it **Ignore**.
- **Interface indexes:** Other interface numbers are Linux interface
  indexes, the same numbers SNMP reports as `ifIndex`, so SNMP names match.
  A PPPoE (or other PPP) interface gets a new index each time it
  reconnects.
- **NAT:** Ingress records are taken before connection tracking and NAT;
  egress records (nftables' mangle postrouting chain) after both. On the
  WAN, ingress records of inbound traffic show the router's public address
  as the destination, which is why the WAN isn't listed. On the LAN side,
  both carry the internal host's own address.
- **Templates:** VyOS resends its IPFIX templates every 20 packets, so a
  new or restarted router's flows decode within seconds.
- **Sampling rate:** The rolling documentation says that `sampling-rate`
  selects flows at random and reports the rate to the collector. If you set
  it, check that the device's health card on the **Devices** page shows it.
- **One entry per collector address:** If another collector runs on the same
  host as Eddymeter, on another port, the setup commands move that entry to
  Eddymeter's port.
- **Source address:** VyOS sends flows from the address of the interface
  that faces Eddymeter, which Eddymeter treats as the router's own address.
  To use another, set
  `set system flow-accounting netflow server 192.0.2.2 source-address <address>`.

</details>

## Sources

The flow commands were **tested in a virtual machine on VyOS rolling
2026.12.01** (IPFIX with LAN-side capture and `enable-egress`, behind source
NAT), as were the SNMPv3 commands (authPriv, SHA and AES): pasting the flow
commands twice changes nothing, and SNMP's interface indexes match the flow
records'. The SNMPv2c commands and the VyOS 1.4 and 1.5 commands follow
VyOS's documentation and CLI definitions and are untested. If something doesn't
work on your router, please
[report a device guide problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml).

- [Flow accounting](https://docs.vyos.io/en/latest/configuration/system/flow-accounting.html)
  (rolling release)
- [SNMP](https://docs.vyos.io/en/latest/configuration/service/snmp.html)
  (rolling release)
- [Flow Accounting](https://docs.vyos.io/en/1.4/configuration/system/flow-accounting.html)
  (VyOS 1.4)
- [Flow Accounting](https://docs.vyos.io/en/1.5/configuration/system/flow-accounting.html)
  (VyOS 1.5)
- [Flow Accounting](https://docs.vyos.io/en/1.3/configuration/system/flow-accounting.html)
  (VyOS 1.3)
- [SNMP](https://docs.vyos.io/en/1.4/configuration/service/snmp.html)
  (VyOS 1.4) and [SNMP](https://docs.vyos.io/en/1.5/configuration/service/snmp.html)
  (VyOS 1.5)
- [Command Line Interface](https://docs.vyos.io/en/latest/cli.html):
  configuration mode, `commit`, `save`, and `exit`
- CLI definitions and configuration scripts in the vyos-1x repository, for
  defaults and limits the documentation doesn't list (the timeouts, the
  collector port range, the required NetFlow server and SNMPv3 engine ID,
  the SNMP community default, the SNMPv3 protocols):
  - rolling release:
    [flow-accounting commands](https://github.com/vyos/vyos-1x/blob/current/interface-definitions/system_flow-accounting.xml.in),
    [flow-accounting script](https://github.com/vyos/vyos-1x/blob/current/src/conf_mode/system_flow-accounting.py),
    [SNMP commands](https://github.com/vyos/vyos-1x/blob/current/interface-definitions/service_snmp.xml.in),
    and [SNMP script](https://github.com/vyos/vyos-1x/blob/current/src/conf_mode/service_snmp.py);
  - VyOS 1.4.0, also for where 1.4 and 1.5 record packets:
    [flow-accounting commands](https://github.com/vyos/vyos-1x/blob/1.4.0/interface-definitions/system_flow-accounting.xml.in),
    [flow-accounting script](https://github.com/vyos/vyos-1x/blob/1.4.0/src/conf_mode/system_flow-accounting.py),
    [exporter template](https://github.com/vyos/vyos-1x/blob/1.4.0/data/templates/pmacct/uacctd.conf.j2),
    [SNMP commands](https://github.com/vyos/vyos-1x/blob/1.4.0/interface-definitions/service_snmp.xml.in),
    and [SNMP script](https://github.com/vyos/vyos-1x/blob/1.4.0/src/conf_mode/service_snmp.py).
    The 1.5 branch
    ([circinus-public-unmaintained](https://github.com/vyos/vyos-1x/tree/circinus-public-unmaintained))
    has the same flow-accounting and SNMP commands.
