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

Devices that [derive direction from addresses](interfaces.md#direction-from-addresses)
don't need interface roles, so they skip the first two checks.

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
