# VyOS

This guide sets up **flow accounting** on VyOS 1.4 (Sagitta, LTS) and 1.5
(Circinus) to send **IPFIX** (NetFlow version 10) to Eddymeter, and turns on
read-only SNMP so Eddymeter can name the router's interfaces. VyOS's rolling
release changed the flow-accounting commands in 2025; see
[Other VyOS versions](#other-vyos-versions).

## Quick setup (IPFIX)

The fastest way to configure a router is Eddymeter's built-in guide: open
**Devices → Add a device** and choose **VyOS** (or, for a router that is
already sending flows, set its device type on its **SNMP & setup** tab) to
get commands with your server's IP address and port filled in.

Or paste these commands into the router's shell (SSH or console), replacing
`192.0.2.2` with your Eddymeter server's IP address, and `eth0` and `eth1`
with the interfaces that carry your traffic (see
[Which interfaces](#which-interfaces-and-double-counting)). The commands
start in operational mode: they enter configuration mode, commit, save, and
leave it again.

```vyos
configure
set system flow-accounting interface eth0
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

Why these settings?

- **`interface`** lists the interfaces whose traffic is recorded. VyOS has no
  "all interfaces" option, so list every interface traffic passes through:
  the WAN (such as `eth0` or `pppoe0`) and each LAN (such as `eth1`, a
  bridge `br0`, or a VLAN `eth1.10`).
- **`enable-egress`** also records traffic as it leaves those interfaces.
  Eddymeter needs those records to tell inbound from outbound traffic; see
  below.
- **`disable-imt`** turns off VyOS's in-memory flow table. VyOS's
  documentation says to disable it in production, as it can overload the
  CPU. Without it, `show flow-accounting` has nothing to show; Eddymeter
  shows the flows instead.
- **`netflow version 10`** is IPFIX, which carries IPv4 and IPv6. VyOS's
  default is NetFlow v9 (also fine); v5 carries IPv4 only.
- **`max-active-life 60`** reports a long connection every minute. VyOS's
  default is 604800 seconds (a week), so a long download would show up very
  late and all at once.
- **`server 192.0.2.2 port 2055`**: VyOS keeps one entry per collector
  address, so pasting the commands again, even with another of Eddymeter's
  ports, replaces the port rather than adding a second target. Collectors
  at other addresses are left alone. VyOS accepts collector ports from 1025
  to 65535.

There's no sampling: every packet is counted. VyOS's documentation warns
that flow accounting on a router with high traffic levels can use a lot of
CPU and affect forwarding. If it does, add
`set system flow-accounting netflow sampling-rate <N>` to count one packet
in *N*, or use [sFlow](sflow.md) with `system sflow` instead.

### Which interfaces, and double counting

VyOS records a packet where it **enters** a listed interface, before the
router has decided where to send it. Those records name the input
interface only; their output interface is `0`, which Eddymeter reads as
"the router itself". With `enable-egress`, VyOS also records each forwarded
packet as it **leaves** a listed interface, with both its input and output
interfaces. So with every traffic-carrying interface listed:

- each forwarded packet appears in **one** record with both interfaces.
  Eddymeter uses these for the **outbound**, **inbound**, and **internal**
  directions, the dashboard, and internet totals, so those count each
  packet once;
- each packet also appears in **one** ingress record with no output
  interface. Eddymeter puts these in the **Router** direction, which on
  VyOS therefore holds a second copy of forwarded traffic as well as the
  router's own traffic. Reports over **All** directions count forwarded
  traffic twice; use **Internet**, **Outbound**, **Inbound**, or
  **Internal** instead.

Without `enable-egress`, every record lands in the Router direction, and the
dashboard stays empty. Leave out an interface and the traffic leaving
through it is missing from Eddymeter.

Because of the ingress copies, the device's health card may say that some
conversations are reported twice. On VyOS that is expected, and doesn't
affect the directions above.

### Verify and approve

Check the router's settings with:

```vyos
show configuration commands | match flow-accounting
```

Within a minute, the router appears on the **Devices** page under **Waiting
for approval**. Approve it, name it, and confirm its interface roles: **WAN**
for the internet-facing interface (such as `eth0` or `pppoe0`) and **LAN**
for the others (such as `eth1`, `br0`, or VLANs). See
[Interfaces and roles](../interfaces.md).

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
("You need to configure at least one NetFlow server"), and `exit` refuses to
leave configuration mode. Turn flow accounting off altogether instead:

```none
delete system flow-accounting
commit
save
exit
```

## SNMP (optional)

Turning on read-only SNMP lets Eddymeter read interface names, descriptions,
and speeds instead of you typing them in (see [SNMP polling](../snmp.md)).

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
set service snmp v3 engineid '000000000000000000000002'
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

- VyOS 1.4 and 1.5 offer SHA (SHA-1) or MD5 authentication and AES (128-bit)
  or DES encryption, and require both authentication and encryption for
  every SNMPv3 user.
- VyOS stores the keys hashed with the router's SNMPv3 **engine ID**, so the
  commands set one: the value from VyOS's own example. If the router already
  has an engine ID for other SNMPv3 users (`show service snmp v3 engineid`
  in configuration mode), leave that line out, because changing the engine
  ID invalidates their keys. Engine IDs should be unique; if one manager
  polls several VyOS routers over SNMPv3, give each its own.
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

### Rolling release

In August 2025, VyOS's rolling release (which leads to the next major
version) replaced the flow-accounting backend and renamed the commands. The
commands above fail there. These are the equivalent commands from the
rolling documentation. They aren't written by Eddymeter's guide or tested,
and that documentation doesn't say which interfaces ingress records carry,
so keep `enable-egress` and check the directions Eddymeter shows:

```none
configure
set system flow-accounting netflow interface eth0
set system flow-accounting netflow interface eth1
set system flow-accounting enable-egress
set system flow-accounting netflow version 10
set system flow-accounting netflow active-timeout 60
set system flow-accounting netflow server 192.0.2.2 port 2055
commit
save
exit
```

| VyOS 1.4 and 1.5 | Rolling |
|---|---|
| `system flow-accounting interface <name>` | `system flow-accounting netflow interface <name>` |
| `netflow timeout max-active-life` (default a week) | `netflow active-timeout` (default 1800 seconds) |
| `netflow timeout` for each protocol | `netflow inactive-timeout` (default 15 seconds) |
| `disable-imt` (in-memory table) | gone: there is no in-memory table |
| `netflow source-address` | per collector: `netflow server <address> source-address` or `source-interface` |
| sFlow under `system flow-accounting sflow` or `system sflow` | `system sflow` only |

The rolling documentation also says that `netflow sampling-rate` selects
flows at random and reports the rate to the collector. The SNMP commands
are the same.

### VyOS 1.3

VyOS 1.3 (Equuleus) documents the same flow-accounting commands as 1.4 and
1.5 (it calls `netflow source-address` `netflow source-ip`), so the commands
above should work there, but this guide is written and checked against the
1.4 and 1.5 documentation only. Older versions aren't covered.

## Known quirks

<details>
<summary>Technical notes: interface indexes, NAT, templates, and sampling</summary>

- **Interface indexes:** Flow records carry Linux interface indexes, the same
  numbers SNMP reports as `ifIndex`, so SNMP names match. A PPPoE (or other
  PPP) interface gets a new index each time it reconnects, so Eddymeter sees
  a new interface; its name suggests the **WAN** role, but check it after a
  reconnect.
- **Records without an output interface:** Ingress records have output
  interface `0` (see [double counting](#which-interfaces-and-double-counting)).
  Only egress records carry both interfaces.
- **NAT:** VyOS 1.4 and 1.5 record ingress packets before NAT and egress
  packets after destination NAT but before source NAT. In egress records,
  the LAN host's own address appears on both outbound and inbound traffic,
  which is what Eddymeter needs to find the internal host. Ingress records
  of inbound traffic show the router's public address as the destination.
  No post-NAT address fields are exported.
- **Templates:** VyOS doesn't document how often it resends IPFIX templates.
  After the router or flow accounting restarts, Eddymeter may drop a few
  packets until the next template arrives; the device's health card counts
  them as template misses.
- **Sampling rate:** The 1.4 and 1.5 documentation doesn't say whether the
  sampling rate is sent to the collector. If you set `sampling-rate`, check
  that the device's health card on the **Devices** page shows it; otherwise
  Eddymeter can't scale the counts.
- **One entry per collector address:** If another collector runs on the same
  host as Eddymeter, on another port, the setup commands move that entry to
  Eddymeter's port.
- **Source address:** VyOS sends flows from the address of the interface
  that faces Eddymeter. If that isn't the address you expect, set
  `set system flow-accounting netflow source-address <address>`.

</details>

## Sources

This guide is **based on vendor documentation and untested**: it follows
VyOS's documentation and CLI definitions for VyOS 1.4 and 1.5. If it doesn't
work on your router, please
[report a device guide problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml).

- [Flow Accounting](https://docs.vyos.io/en/1.4/configuration/system/flow-accounting.html)
  (VyOS 1.4)
- [Flow Accounting](https://docs.vyos.io/en/1.5/configuration/system/flow-accounting.html)
  (VyOS 1.5)
- [Flow accounting](https://docs.vyos.io/en/latest/configuration/system/flow-accounting.html)
  (rolling release)
- [Flow Accounting](https://docs.vyos.io/en/1.3/configuration/system/flow-accounting.html)
  (VyOS 1.3)
- [SNMP](https://docs.vyos.io/en/1.4/configuration/service/snmp.html)
  (VyOS 1.4) and [SNMP](https://docs.vyos.io/en/1.5/configuration/service/snmp.html)
  (VyOS 1.5)
- [sFlow](https://docs.vyos.io/en/1.4/configuration/system/sflow.html)
  (VyOS 1.4)
- [Command Line Interface](https://docs.vyos.io/en/1.4/cli.html)
  (VyOS 1.4): configuration mode, `commit`, `save`, and `exit`
- VyOS 1.4.0 CLI definitions and configuration scripts in the vyos-1x
  repository, for defaults and settings the documentation doesn't list (the
  timeouts, the collector port range, the SNMP community default, the
  SNMPv3 protocols) and for where packets are recorded:
  [flow-accounting commands](https://github.com/vyos/vyos-1x/blob/1.4.0/interface-definitions/system_flow-accounting.xml.in),
  [flow-accounting script](https://github.com/vyos/vyos-1x/blob/1.4.0/src/conf_mode/system_flow-accounting.py),
  [exporter template](https://github.com/vyos/vyos-1x/blob/1.4.0/data/templates/pmacct/uacctd.conf.j2),
  [SNMP commands](https://github.com/vyos/vyos-1x/blob/1.4.0/interface-definitions/service_snmp.xml.in),
  and [SNMP script](https://github.com/vyos/vyos-1x/blob/1.4.0/src/conf_mode/service_snmp.py).
  The 1.5 branch
  ([circinus-public-unmaintained](https://github.com/vyos/vyos-1x/tree/circinus-public-unmaintained))
  has the same flow-accounting and SNMP commands.
