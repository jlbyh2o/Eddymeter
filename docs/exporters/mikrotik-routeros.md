# MikroTik RouterOS v7: Traffic Flow (IPFIX)

These notes describe what RouterOS v7 exports with **Traffic Flow** set to
IPFIX, based on packet captures from a MikroTik router running RouterOS 7.25.1 with
VLANs on a bridge, IPv4 masquerade NAT, FastTrack enabled, and native IPv6.
They guide how Flowalyzer decodes, stores, and counts MikroTik flows.

Addresses below use documentation ranges: `192.0.2.0/24` is a LAN,
`198.51.100.7` is the router's public address, and `203.0.113.5` is a server
on the internet.

## Recommended configuration

```routeros
/ip traffic-flow set enabled=yes interfaces=all active-flow-timeout=1m inactive-flow-timeout=15s
/ip traffic-flow target add dst-address=<flowalyzer-ip> port=2055 version=ipfix
```

- **`active-flow-timeout=1m`:** the default of 30 minutes means a long-lived
  connection isn't reported until it ends or 30 minutes pass, so charts show
  late, spiky traffic. One minute keeps reports close to real time.
- **`interfaces=all`:** this does **not** cause duplicate records (see below).
- **Target comments:** `target add` doesn't accept a `comment` parameter.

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
