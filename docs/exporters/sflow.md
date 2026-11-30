# sFlow switches

Many managed switches, and some routers and firewalls, export **sFlow v5**
instead of NetFlow or IPFIX. sFlow doesn't track connections: the switch
copies the first bytes of one packet in every *N* (the sampling rate) and
sends them to the collector with the ports the packet came in and went out
on. Flowalyzer decodes each sample and scales it by the sampling rate, so
reports estimate the real traffic.

Addresses below use documentation ranges: `192.0.2.2` is Flowalyzer and
`192.0.2.20` is a switch's management address.

## Configure the switch

Every vendor's menus differ, but sFlow settings are much the same
everywhere. Look for **sFlow** under monitoring or management.

| Setting | Value |
|---|---|
| Collector (receiver) address | Flowalyzer's address, such as `192.0.2.2` |
| Collector port | UDP `6343`, the standard sFlow port |
| Agent address | The switch's management address, such as `192.0.2.20` |
| Sampling rate | See [Choosing a sampling rate](#choosing-a-sampling-rate) |
| Sampled ports | The ports whose traffic you want to see; usually all of them |
| Sampling direction | Ingress (received traffic), if the switch asks |
| Counter polling interval | Any; 30 seconds is fine, or off |
| Maximum header size | The default, usually 128 bytes |
| Maximum datagram size | The default, usually 1400 bytes |

The collector port must be one Flowalyzer listens on. By default it listens
for sFlow on UDP 6343; the **Flow collection** section of the Settings page
lists the ports in use and lets you change them (see
[Settings](../settings.md#flow-collection)). Every port accepts every
protocol, so a switch that can only send to port 2055, for example, works
too.

Once the first samples arrive, the switch appears on the **Devices** page as
a pending device with the protocol *sFlow*. Approve it and give it a name;
until then its samples are discarded.

Some switches send sFlow only after a receiver *and* a sampler are set on
each port, and some stop exporting when a receiver's timeout runs out. If
nothing arrives, check that the receiver has no timeout (or a long one) and
that sampling is turned on for the ports, not just globally.

### Choosing a sampling rate

The sampling rate *N* means one packet in every *N* is sampled. A lower *N*
gives more accurate totals but more work for the switch and more data for
Flowalyzer. Common starting points, by port speed, are:

| Port speed | Sampling rate |
|---|---|
| 100 Mb/s | 1 in 100 |
| 1 Gb/s | 1 in 1,000 |
| 10 Gb/s | 1 in 10,000 |
| 25 Gb/s and up | 1 in 25,000 or more |

These suit busy links. On a lightly used network, such as a small office,
a lower *N* (1 in 256 or 1 in 512 on gigabit ports) gives better numbers at
little cost.

Accuracy depends on the number of samples a report covers, not on the
traffic volume: with *n* samples, a total is within about ±196/√*n* percent
of the real value 95% of the time. 1,000 samples are good to about ±6%,
10,000 to about ±2%. Totals over long periods and busy hosts are accurate;
a host that sent a few packets in a short window may not show up at all.

### Avoid counting traffic twice

- Sample each packet once. Most switches sample on ingress only, so turning
  sFlow on for every port samples each packet once, on the port it entered.
  If the switch can sample both directions, choose ingress.
- If several switches, or a switch and a router, see the same traffic,
  their reports add up to more than the real total. Mark the interfaces
  that duplicate another device's view as `ignore` (see
  [Interfaces and roles](../interfaces.md)).

## What Flowalyzer reads

For each **flow sample** (compact or expanded), Flowalyzer reads:

- the sampling rate, input interface, and output interface;
- the **raw packet header**: Ethernet MAC addresses, the 802.1Q VLAN ID (the
  outer one, with stacked tags), IPv4 or IPv6 addresses (IPv6 extension
  headers are skipped), the IP protocol, TCP, UDP, and SCTP ports, and TCP
  flags. Ports are left empty for non-first fragments and for headers cut
  short before the ports;
- the **extended switch** record's input and output VLANs, which take
  precedence over the VLAN tag in the header (access ports carry no tag);
- when an agent sends decoded **IPv4**, **IPv6**, or **Ethernet** records
  instead of the raw header, the same fields from those.

Each sample becomes one flow record:

- **Bytes** are the sampled frame's length multiplied by the sampling rate,
  and **packets** are the sampling rate. sFlow reports the length of the
  whole frame on the wire, Ethernet header included, so byte totals run a
  few percent higher than NetFlow and IPFIX totals, which count IP bytes.
- The record's time is when the datagram arrived: sFlow samples are single
  packets, not flows with a start and end.

Flowalyzer skips, without error:

- **counter samples**, which carry interface counters (they may be used
  later);
- samples of non-IP frames, such as ARP and spanning tree;
- drop notifications, vendor-specific samples and records, and formats it
  doesn't know, as the sFlow specification requires.

A datagram whose structure is broken, for example a sample longer than the
datagram, is counted as a decode error on the device's page, and none of
its samples are kept. sFlow versions before 5 are counted as unsupported.

### Interfaces

sFlow identifies interfaces by SNMP `ifIndex`, as NetFlow does, and
Flowalyzer discovers each switch's interfaces from its samples. Some values
have special meanings:

| sFlow value | Stored as | Meaning |
|---|---|---|
| An ifIndex | That ifIndex | A single port |
| `0` | `0` | Unknown interface |
| `0x3FFFFFFF` | `0` | The switch itself (traffic to or from its own address) |
| Format 1, "discarded" | `0` (output) | The switch dropped the packet, for example by an ACL |
| Format 2, "multiple" | `0` (output) | The packet went out several ports: broadcast, multicast, or flooding to an unknown destination |

Interface `0` is how flow records say "the device itself", so dropped and
flooded packets count toward the **Router** direction in reports, alongside
traffic addressed to the switch.

### Device identity

Like every other exporter, an sFlow device is identified by the **source
address of its datagrams**, not by the agent address inside them. They are
usually the same. If they differ, for example because the switch sends from
a different interface than its agent address, the Devices page shows the
source address, and that is the address to approve. Using the source
address keeps one rule for all protocols and means a device can't appear
under an address it merely claims.

One consequence: an sFlow relay that forwards datagrams from several agents
appears as a single device. Point switches at Flowalyzer directly.
