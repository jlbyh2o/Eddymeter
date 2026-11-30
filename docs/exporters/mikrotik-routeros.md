# MikroTik RouterOS v7: Traffic Flow (IPFIX)

These notes describe what RouterOS v7 exports with **Traffic Flow** set to
IPFIX, based on packet captures from a MikroTik router running RouterOS 7.25.1 with
VLANs on a bridge, IPv4 masquerade NAT, FastTrack enabled, and native IPv6.
They guide how Flowalyzer decodes, stores, and counts MikroTik flows.

Addresses below use documentation ranges: `192.0.2.0/24` is a LAN with
Flowalyzer at `192.0.2.2`, `198.51.100.7` is the router's public address,
and `203.0.113.5` is a server on the internet.

## Recommended configuration

The easiest way to set up a router is the **MikroTik RouterOS** helper in
Flowalyzer: on the **Devices** page, choose **Add a device**, or open a
device that is marked as MikroTik. It fills in this server's address and a
port the collector listens on, and shows commands to paste into the router's
terminal (WinBox, WebFig, or SSH). They are the same as the ones below, with
`192.0.2.2` replaced by Flowalyzer's address and `2055`, `4739`, and `6343`
(the default ports) by the ports it listens on:

```routeros
/ip traffic-flow set enabled=yes interfaces=all active-flow-timeout=1m inactive-flow-timeout=15s
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=2055]
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=4739]
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=6343]
/ip traffic-flow target add dst-address=192.0.2.2 port=2055 version=ipfix
```

- **`active-flow-timeout=1m`:** the default of 30 minutes means a long-lived
  connection isn't reported until it ends or 30 minutes pass, so charts show
  late, spiky traffic. One minute keeps reports close to real time.
- **`inactive-flow-timeout=15s`:** the RouterOS default, set explicitly so
  every router is configured the same way.
- **`interfaces=all`:** this does **not** cause duplicate records (see below).
- **Removing existing targets first:** the `remove` lines delete any target
  that already points at Flowalyzer's address on one of its ports. Pasting the
  commands again, or switching to another port, leaves exactly one target, so
  the router never sends Flowalyzer each flow twice. Targets for other
  collectors are left alone.
- **Target comments:** `target add` doesn't accept a `comment` parameter.

To check the configuration:

```routeros
/ip traffic-flow print
/ip traffic-flow target print
```

To stop sending flows to Flowalyzer, remove its target. Traffic Flow is
turned off only if no other targets remain; the timeouts are left as they
are:

```routeros
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=2055]
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=4739]
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=6343]
:if ([:len [/ip traffic-flow target find]] = 0) do={/ip traffic-flow set enabled=no}
```

Within a minute of the first flows, the router appears on the Devices page
as pending. Its flows are stored once an admin approves it.

## Templates

RouterOS sends two templates, both in observation domain 0:

| Template | Used for | Notable fields |
|---|---|---|
| 258 | IPv4 | addresses and ports, `INPUT_SNMP`/`OUTPUT_SNMP`, MAC addresses, next hop, TCP flags, and the **post-NAT** source and destination addresses and ports (IEs 225–228) |
| 259 | IPv6 | the same, with IPv6 addresses and flow label; no NAT fields |

Both templates include:

- 64-bit packet and byte counters,
- `FIRST_SWITCHED`/`LAST_SWITCHED` in milliseconds of router uptime,
- `systemInitTimeMilliseconds` (the router's boot time). Absolute flow times
  are the boot time plus the switched values.

Templates are refreshed every 20 packets by default, so after a collector
restart, records may arrive briefly before their template. Flowalyzer keeps
such records and decodes them once the template arrives.

## Interfaces

- `INPUT_SNMP` and `OUTPUT_SNMP` are SNMP `ifIndex` values. They match
  `/interface print oid` and what an SNMP poller reads.
- **Routed (layer 3) interfaces are reported:** the bridge itself, VLAN
  interfaces, and routed ports such as the WAN port. Individual bridge member
  ports are not.
- **Interface `0` is the router itself.** Traffic to or from the router
  (DNS, ping, management) has `0` as its input or output interface.

Flowalyzer lists these interfaces by number as their flows arrive. Name them
after their RouterOS names (for example `ether1`, `bridge`, `vlan20`, or
`pppoe-out1`) so reports are readable, and check the suggested roles: the
WAN port, or the PPPoE or LTE interface on top of it, is WAN; the bridge and
VLAN interfaces are LAN. See [Interfaces and roles](../interfaces.md).

## One record per direction, not per interface

Each direction of a forwarded connection produces **exactly one record**,
carrying both the input and output interfaces. A 50 MB IPv4 download through
NAT produced exactly two records:

| Direction | Source → destination (as received) | In → out | Post-NAT |
|---|---|---|---|
| Upload | `192.0.2.10:47002` → `203.0.113.5:443` | LAN → WAN | source → `198.51.100.7:47002` |
| Download | `203.0.113.5:443` → `198.51.100.7:47002` | WAN → LAN | destination → `192.0.2.10:47002` |

Traffic between VLANs, IPv6 traffic, and traffic to the router itself
behaved the same way: one record per direction. Enabling Traffic Flow on all
interfaces doesn't duplicate traffic, and the byte counts matched the
transfer.

**FastTrack:** connections accelerated by a `fasttrack-connection` firewall
rule were still fully counted.

## NAT

Record addresses are as the packet arrived; the post-NAT fields hold the
translated values:

- **Outbound** (LAN → WAN): the source is the internal host; the post-NAT
  source is the router's public address.
- **Inbound** (WAN → LAN): the destination is the router's public address;
  the **post-NAT destination is the internal host**.

So the internal host for any record crossing the WAN is the pre-NAT source
for outbound records and the post-NAT destination for inbound records.

## Other observations

- **IPv6 packet counts:** they can be noticeably lower than the bytes
  suggest (for example, about 6 KB per packet). Byte counts are accurate;
  treat IPv6 packet counts as approximate.
- **Same-interface records:** some records have the same input and output
  interface (for example, traffic routed back out the interface it arrived
  on).
