# MikroTik RouterOS

Eddymeter works out of the box with MikroTik RouterOS v7 **Traffic Flow**
(IPFIX), including VLANs on bridges, IPv4 masquerade NAT, FastTrack, and IPv6.

## Quick setup (IPFIX)

The fastest way to configure a router is Eddymeter's built-in guide: open
**Devices → Add a device** and choose **MikroTik RouterOS** (or, for a router
that is already sending flows, set its device type on its **SNMP & setup**
tab) to get commands pre-filled with your server's IP address and active
ports.

Or paste these commands into WinBox, WebFig, or SSH—replacing `192.0.2.2` with
your Eddymeter server's IP address:

```routeros
/ip traffic-flow set enabled=yes interfaces=all active-flow-timeout=1m inactive-flow-timeout=15s
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=2055]
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=4739]
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=6343]
/ip traffic-flow target add dst-address=192.0.2.2 port=2055 version=ipfix
```

Why these settings?

- **`active-flow-timeout=1m`** keeps charts near real time instead of waiting
  for RouterOS's 30-minute default.
- **`interfaces=all`** is safe—RouterOS exports one record per traffic
  direction, not per interface, so it won't double-count traffic.
- The **`remove`** lines make the snippet safe to re-run without creating
  duplicate targets (other collectors are untouched).

### Verify and approve

Check the router configuration with:

```routeros
/ip traffic-flow print
/ip traffic-flow target print
```

Within a minute, the router appears on the **Devices** page as pending.
Approve it, name it, and confirm its **WAN** (e.g., `ether1`, `pppoe-out1`)
and **LAN** (e.g., `bridge`, VLANs) interface roles. See
[Interfaces and roles](../interfaces.md).

### Stop exporting

To remove Eddymeter as a target (and disable Traffic Flow only if no other
targets remain):

```routeros
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=2055]
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=4739]
/ip traffic-flow target remove [find dst-address=192.0.2.2 port=6343]
:if ([:len [/ip traffic-flow target find]] = 0) do={/ip traffic-flow set enabled=no}
```

## SNMP (optional)

Turning on read-only SNMP lets Eddymeter pull interface names, comments, and
speeds automatically instead of entering them by hand (see
[SNMP polling](../snmp.md)).

The **SNMP** tab on a MikroTik device's page generates these commands with
your values filled in. If pasting by hand, replace `192.0.2.2` and the
`CHANGE-ME-*` placeholders first.

**Option A: SNMPv3 (recommended)** — uses SHA-256 authentication and AES
encryption (keys must be at least 8 characters; set the same values in
Eddymeter):

```routeros
/snmp community remove [find name="eddymeter"]
/snmp community add name="eddymeter" addresses=192.0.2.2/32 security=private authentication-protocol=SHA256 authentication-password="CHANGE-ME-AUTH-KEY" encryption-protocol=AES encryption-password="CHANGE-ME-PRIVACY-KEY" read-access=yes write-access=no
/snmp set enabled=yes
```

**Option B: SNMP v2c** — simpler, but the community travels in clear text:

```routeros
/snmp community remove [find name="CHANGE-ME-COMMUNITY"]
/snmp community add name="CHANGE-ME-COMMUNITY" addresses=192.0.2.2/32 security=none read-access=yes write-access=no
/snmp set enabled=yes
```

**Lock down the default community:** Once SNMP is enabled, RouterOS's default
`public` community becomes reachable from any address. Unless something else
uses it, restrict it to localhost and disable write access:

```routeros
/snmp community set [find default=yes] addresses=127.0.0.1/32 write-access=no
```

### Verify or remove SNMP

Check the SNMP configuration:

```routeros
/snmp print
/snmp community print
```

If `/snmp print` shows a `src-address` that differs from the IP the router
sends flows from, enter it in the **Address** field of the device's SNMP
settings in Eddymeter.

To remove Eddymeter's SNMP access later, delete its community (and run
`/snmp set enabled=no` if nothing else uses SNMP):

For SNMPv3:

```routeros
/snmp community remove [find name="eddymeter"]
```

For SNMP v2c:

```routeros
/snmp community remove [find name="CHANGE-ME-COMMUNITY"]
```

<details>
<summary>Technical notes: RouterOS IPFIX templates, NAT, FastTrack, and quirks</summary>

- **Templates:** RouterOS exports IPv4 (template 258, including post-NAT
  source/destination IPs and ports, IEs 225–228) and IPv6 (template 259) in
  observation domain 0, refreshing templates every 20 packets.
- **No duplicate counting:** Each forwarded connection emits one record per
  direction with both `INPUT_SNMP` and `OUTPUT_SNMP` (`ifIndex`) populated.
  Only layer-3 interfaces (routed ports, bridges, VLANs) are reported, not
  individual bridge member ports. Interface `0` is the router itself.
- **NAT handling:** Outbound records carry the internal host as pre-NAT
  source; inbound records carry the internal host as post-NAT destination.
  Eddymeter uses both to identify `internal.host` accurately.
- **FastTrack:** Connections accelerated by `fasttrack-connection` rules are
  still fully counted.
- **SNMPv3 AES256 note:** Use AES (128-bit) as shown above; RouterOS's AES256
  key derivation is undocumented.
- **IPv6 packet counts:** RouterOS IPv6 packet counts can be approximate (byte
  counts are accurate).

</details>

## Sources

This guide is **tested on hardware** with RouterOS 7. It follows MikroTik's
RouterOS documentation:

- [Traffic Flow](https://help.mikrotik.com/docs/spaces/ROS/pages/21102653/Traffic+Flow)
  (RouterOS v7)
- [SNMP](https://help.mikrotik.com/docs/spaces/ROS/pages/8978519/SNMP)
  (RouterOS v7)

If it doesn't work on your router, please
[report a device guide problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml).
