# sFlow switches

Many managed switches—and some routers and firewalls—export **sFlow v5**
instead of NetFlow or IPFIX. Rather than tracking connections, the switch
samples one packet out of every *N* and sends its header to Eddymeter, which
scales the sample by *N* to estimate real traffic.

## Configure the switch

Menus vary by vendor, but look for **sFlow** under monitoring or management
and enter these settings:

| Setting | Recommended value |
|---|---|
| **Collector (receiver) address** | Your Eddymeter server's IP address |
| **Collector port** | UDP `6343` (default sFlow port; customizable in [Settings](../settings.md#flow-collection)) |
| **Agent address** | The switch's management IP address |
| **Sampling rate** | See [Choosing a sampling rate](#choosing-a-sampling-rate) |
| **Sampled ports** | The ports you want to monitor (usually all active ports) |
| **Sampling direction** | **Ingress** (received traffic), if the switch asks |
| **Counter polling interval** | `30` seconds, or off |
| **Max header / datagram size** | Leave at defaults (typically `128` / `1400` bytes) |

Once samples start arriving, the switch appears on the **Devices** page as a
pending *sFlow* device. Approve it, name it, and set its interface roles.

> **Tips if nothing shows up:**
> - Some switches require configuring both a **receiver** and a per-port
>   **sampler**, and some stop sending when a receiver timeout expires (set
>   the timeout to unlimited/maximum if offered).
> - Point switches at Eddymeter directly rather than through an sFlow relay:
>   Eddymeter identifies devices by the UDP packet's source IP, so a relay
>   would merge multiple switches into one device.

## Choosing a sampling rate

Sampling rate *N* means 1 in every *N* packets is sampled. Lower values give
tighter accuracy; higher values keep switch CPU and collector volume low.

| Port speed | Busy link | Lightly used office link |
|---|---|---|
| 100 Mb/s | `100` | `100` |
| 1 Gb/s | `1000` | `256` – `512` |
| 10 Gb/s | `10000` | `2048` – `4096` |
| 25 Gb/s+ | `25000+` | `10000+` |

Totals over longer windows and busy hosts converge quickly (roughly ±6% after
1,000 samples and ±2% after 10,000 samples); a quiet host that only sent a few
packets may not appear in a short window.

## Avoid counting traffic twice

- **Sample ingress only.** Turning on ingress sampling on every port samples
  each packet once as it enters the switch. Avoid enabling both ingress and
  egress on all ports.
- **Watch for overlap with routers.** If both a switch and an edge router
  export to Eddymeter, mark the overlapping uplink interface as **Ignore** on
  one of them (see [Interfaces and roles](../interfaces.md)). Eddymeter's
  [device health checks](../devices.md#counting-checks) will also flag
  double-counted traffic.

<details>
<summary>Technical details: sFlow decoding and special interfaces</summary>

- **Decoded fields:** Compact and expanded flow samples (raw Ethernet/IPv4/IPv6
  headers, 802.1Q VLAN tags, TCP/UDP/SCTP ports, TCP flags, plus extended
  switch VLAN records and decoded IPv4/IPv6/Ethernet records).
- **Frame vs. IP bytes:** sFlow measures full wire frame length (including the
  Ethernet header), so totals run a few percent higher than NetFlow/IPFIX IP
  byte counts. Each sample's timestamp is its arrival time.
- **Ignored safely:** Counter samples, non-IP frames (ARP, STP), drop
  notifications, and vendor-specific formats are skipped without error.
  Malformed datagrams increment decode errors; sFlow versions before v5 count
  as unsupported.
- **Special interface values:** `0` (unknown), `0x3FFFFFFF` (switch itself),
  format 1 (discarded/ACL drop), and format 2 (broadcast/multicast/flooded)
  are stored as interface `0` and appear under the **Router** direction.
- **Device identity:** Every exporter is keyed by UDP packet source IP, not
  the sFlow agent address field. If a switch sends from a different IP than
  its agent address, approve the source IP shown on the Devices page.

</details>
