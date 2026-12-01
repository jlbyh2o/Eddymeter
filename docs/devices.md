# Devices

A **device** is any router, firewall, or switch sending flow data to Eddymeter.
Eddymeter identifies each device by the source IP address of its export
packets.

1. Point a router or switch at Eddymeter: open **Devices → Add a device** and
   choose the device type for a guide with this server's address and port
   filled in (see [MikroTik RouterOS](exporters/mikrotik-routeros.md) or
   [sFlow switches](exporters/sflow.md)). If your device isn't listed, the
   generic NetFlow/IPFIX and sFlow guides at the end of the list cover it.
2. Within seconds, it appears on the **Devices** page under **Waiting for
   approval**. Flows are discarded until an admin approves it and gives it a
   name.
3. Confirm each interface's role (**WAN** or **LAN**) on the device's page so
   traffic directions and totals are accurate (see
   [Interfaces and roles](interfaces.md)). For an exporter that doesn't
   report usable interfaces, set **Direction from** to **Addresses** on its
   **Interfaces** tab instead.

With [SNMP](snmp.md) set up, Eddymeter also reads the device's vendor and,
if the device has no type yet, suggests the matching guide on its **SNMP &
setup** tab (see [Detecting the device's vendor](snmp.md#detecting-the-devices-vendor)).
It never changes a device's type by itself.

You can also **ignore** a pending device to keep discarding its flows without
cluttering the approval queue, or **delete** a device to forget it (it will
reappear as pending if it keeps exporting).

![A device's page: its address, health, and flow rate history, with tabs for interfaces and SNMP](images/device-light.webp#gh-light-mode-only)
![A device's page: its address, health, and flow rate history, with tabs for interfaces and SNMP](images/device-dark.webp#gh-dark-mode-only)

## Device health

Every approved device gets a health status on the **Devices** list and a
detailed **Health** card on its own page:

| Status | Meaning |
|---|---|
| **OK** | Flows are arriving and no problems were detected. |
| **Warning** | A decode/collection error occurred in the last hour, or a counting check flagged an issue. |
| **Not receiving** | No packets have arrived from the device for 10 minutes or more. |

Hover over a non-OK status badge to see the exact reason.

### Collection counters

The **Health** card shows live packet/flow rates, the 24-hour flow-rate chart,
recent sampling rates, and error counters (decode errors, unsupported
protocols, template misses, dropped data sets, rejected templates, and queue
drops). Brief template misses right after a router or Eddymeter restart are
normal—Eddymeter buffers those packets until the template arrives.

### Counting checks

Eddymeter periodically checks the last hour of traffic on each approved device
for common setup mistakes that skew totals:

| Hint | What it means | How to fix it |
|---|---|---|
| **Interfaces carry traffic but have no role** | Traffic on unassigned interfaces gets the direction *unknown* and is omitted from internet totals. | Assign each active interface a role on the **Interfaces** tab. |
| **No interface is marked WAN** | The device carries traffic, but nothing is marked as facing the internet, so outbound/inbound totals stay at zero. | Mark your internet-facing interface(s) as **WAN**. |
| **Conversations also reported by another device** | Two approved devices (for example, a core switch and an edge router) are reporting the same traffic, causing double-counting. | Mark the overlapping interfaces as **Ignore** on one device, filter reports by device, or stop exporting from one of them. |
| **Conversations reported twice** | One device exports the same conversation twice (usually both ingress and egress on every interface). | Export ingress only, or mark one side's interfaces as **Ignore**. |
| **The sampling rate changed** | The device switched sampling rates during the last 24 hours. Totals remain scaled accurately, but precision changed. | Verify the change was intentional in the device's flow settings. |
| **Records use different sampling rates** (note) | Multiple sampling rates are active (common when switches sample different port speeds at different rates). | No action needed unless unexpected. |
| **Traffic of a prefix counts as transit** | Only for devices that [derive direction from addresses](interfaces.md#direction-from-addresses): much of the traffic is *transit*, and public IPv6 prefixes behind it look like your LAN, most often the prefix your provider delegates to the router. Their hosts count as external, so their traffic is left out of internet totals. | Click **Add as internal network** next to a suggested prefix, or **Dismiss** it if it isn't yours. |

Devices that [derive direction from addresses](interfaces.md#direction-from-addresses)
don't need interface roles, so they skip the first two checks.

### Suggested internal networks

A device that derives direction from addresses counts an address as internal
only if it is private, link-local, loopback, multicast, or broadcast, or in a
[subnet label](subnet-labels.md) marked **Internal network**. LAN hosts with
public addresses, usually IPv6 addresses from the prefix your provider
delegates, count as external, so their conversations come out as *transit*
instead of outbound and inbound.

When at least 5% of such a device's traffic in the last hour is transit, the
health check looks for the IPv6 /64s behind it that look like LAN prefixes and
suggests up to three of them, busiest first, each with its share of the
device's traffic. A /64 looks local when its hosts talked to at least 10
different remote /48 networks in transit records: LAN hosts talk to many
networks, while a remote service, however busy, talks only to your prefix. A
suggestion needs at least 1% of the device's traffic. IPv4 isn't suggested:
public IPv4 LANs are rare, and their prefix length can't be guessed from the
traffic; add those as subnet labels yourself.

Admins get two buttons per suggestion; viewers see the suggestions only:

- **Add as internal network** creates a subnet label named, for example,
  "LAN IPv6 2001:db8:1:2::/64", with **Internal network** checked. It's a
  normal label: it's recorded in the audit log, you can rename or widen it
  later (for example, to the whole /56 or /48 your provider delegates), and
  like every label it applies to past traffic too.
- **Dismiss** stops suggesting the prefix for this device. Dismissed prefixes
  are listed under the counting checks, with **Suggest again** to undo, and
  are kept in [configuration backups](backup.md).

Prefixes a label already covers aren't suggested: a label with the same
network, or a label marked internal around it.

<details>
<summary>How duplicate-counting checks work</summary>

Checks run at most once a minute over the last hour of traffic (role hints
clear immediately when you assign a role). To keep overhead low, duplicate
checks inspect a deterministic 1-in-16 sample of conversations and warn only
when at least 20 sampled conversations and 5% of the device's traffic are
affected. Comparisons use the LAN-side address (including post-NAT
destinations), so a router's NATed record matches a switch behind it. Active
flow timeouts that split a long connection into multiple records are not
flagged as duplicates.

</details>

For programmatic access to device health, see
[HTTP API](api.md#devices-and-health).
