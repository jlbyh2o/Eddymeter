# Devices

A device is a router or switch that sends flows to Eddymeter. It is
identified by the source address of its export packets.

- A new exporter appears on the **Devices** page under **Waiting for
  approval** a few seconds after its first packets arrive. Its flows are
  discarded until an admin approves it and gives it a name.
- An admin can **ignore** a device instead: its flows keep being discarded,
  and it no longer waits for approval.
- Deleting a device forgets it. If it is still sending, it comes back as a
  new pending device.

![A device's page: its address, health, and flow rate history, with tabs for interfaces and SNMP](images/device-light.webp#gh-light-mode-only)
![A device's page: its address, health, and flow rate history, with tabs for interfaces and SNMP](images/device-dark.webp#gh-dark-mode-only)

Setup guides: [MikroTik RouterOS](exporters/mikrotik-routeros.md) and
[sFlow switches](exporters/sflow.md). Each device's interfaces need roles;
see [Interfaces and roles](interfaces.md).

## Device health

Device health tells you whether a device's data can be trusted: whether its
flows arrive and decode, and whether any of its traffic is likely counted
twice or in the wrong direction.

### Status on the devices list

Every approved device has a health status in the **Health** column:

| Status | Meaning |
|---|---|
| **OK** | Flows are arriving and no check found a problem. |
| **Warning** | A collection problem in the last hour, or a counting check below found something. |
| **Not receiving** | No packets from the device for 10 minutes or more. |

Hover over or focus a status other than OK to see the reasons. Pending and
ignored devices have no status, because their flows aren't stored.

### Collection

The **Health** card on a device's page shows:

- **Packets** and **Flows**: export packets and flow records per second.
- **Last packet**: when the latest packet arrived.
- **Counters**, since the collector started tracking the device (when
  Eddymeter started, or when the device resumed sending after an hour of
  silence):
  - **Decode errors**: packets that couldn't be decoded.
  - **Unsupported packets**: packets of a protocol or version Eddymeter
    doesn't decode, such as sFlow v4.
  - **Template misses**: NetFlow v9 or IPFIX data that arrived before its
    template. This is normal for a moment after the device or Eddymeter
    restarts: the data is kept and decoded once the template arrives.
  - **Dropped data sets**: data whose template never arrived, or didn't
    match it.
  - **Rejected templates**: templates ignored because the device sent too
    many or used invalid template IDs.
  - **Queue drops**: packets dropped because decoding fell behind.
- **Latest problem**: the most recent error message, and when it happened.
  A problem in the last hour makes the status Warning.
- **Flow rate, last 24 hours**: flow records stored per second, in
  5-minute steps. It is read from the stored flows, so it survives restarts
  and shows gaps when the device stopped sending.
- **Sampling rate, last 24 hours**: each sampling rate seen in the device's
  records, how many records used it, and when it was last seen.

### Counting checks

Eddymeter checks each approved device's recent traffic for signs that
reports count it wrongly. The checks run over the last hour of traffic, at
most once a minute, so a hint can take a minute to appear or go away. Hints
about roles go away as soon as you set the role.

| Hint | What it means | What to do |
|---|---|---|
| **Interfaces carry traffic but have no role** | Traffic through these interfaces gets the direction *unknown*, so reports can't tell whether it is outbound, inbound, or internal, and leave it out of internet usage. If less than 1% of the device's traffic is affected, this is a note rather than a warning. | Give each interface a role. |
| **No interface is marked WAN** | The device carries traffic between its interfaces, but none of them faces the internet. Eddymeter counts each conversation once where it crosses from a LAN to a WAN interface, so nothing counts as outbound or inbound. | Mark the interfaces that face the internet as WAN. |
| **Conversations also reported by another device** | Another approved device reports many of the same conversations (same addresses, ports, and protocol in the same minute), so reports over both devices count them twice. Typical cause: a core switch and the edge router both export the same traffic. | Mark the interfaces facing the other device as Ignore on one of them, filter reports by device, or stop exporting from one of them. |
| **Conversations reported twice** | The device reports the same conversation twice: on two interface pairs, or as two identical records (same interfaces, start time, and bytes). Typical cause: exporting flows both where traffic enters and where it leaves, on every interface. | Export flows in one direction only (ingress), or mark one side's interfaces as Ignore. |
| **The sampling rate changed** | The device's records used one sampling rate earlier in the last day and another now: the old rate stopped before the new one started. Eddymeter scales traffic by each record's rate, so totals stay comparable, but their accuracy changed. | If you didn't change it, check the device's flow export settings. |
| **Records use different sampling rates** (note) | Recent records use more than one rate. Some devices sample each interface at its own rate, which is fine. | Nothing, unless it's unexpected. |

A flow that the exporter splits into several records (for example every
minute, with an active timeout) is not a duplicate: those records start at
different times. Identical records are only compared for unsampled flows,
because sampled records (sFlow) are single packets.

The two duplicate checks look at a sample of about one conversation in 16,
chosen by a hash of the conversation so every device samples the same ones.
They warn only when at least 20 sampled conversations and 5% of the device's
sampled conversations are affected. Conversations are compared from the LAN
side: for records with post-NAT addresses, the post-NAT destination is used,
so a router's record of inbound traffic matches a switch's record of the same
packets behind it.

### API

`GET /api/devices` includes a `health` object (`status` and `reasons`) for
each approved device. `GET /api/devices/{id}/health` returns the full report:
the device with its live counters, the flow-rate history (`flow_rate`), the
sampling rates, and the hints, each with a `kind`, `severity` (`warning` or
`note`), `title`, and `detail`.
