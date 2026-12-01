# Interfaces and roles

Eddymeter uses each interface's **role** to decide whether traffic is
outbound, inbound, internal, or to/from the router itself:

| Role | Use for |
|---|---|
| **WAN** | Interfaces facing the internet or an external network |
| **LAN** | Internal networks (bridges, VLANs, office LAN, guest Wi-Fi) |
| **Ignore** | Traffic to exclude by default (tunnels, management links, or links duplicated by another exporter) |

Unassigned interfaces still have their flows stored, but their traffic gets
the direction *unknown* and is left out of internet totals until you assign a
role. Because roles are applied at query time, fixing a role fixes historical
reports too.

## Direction from addresses

Roles only work when the exporter reports the interfaces each packet enters
and leaves by. Some don't: softflowd (OpenWrt, generic Linux) reports its
capture interface as both input and output, VyOS reports an output
interface of 0 or 65535 for traffic it records as it enters, and EdgeOS
records packets as they enter, before routing. For such a device, open its
**Interfaces** tab and set **Direction from** to **Addresses** (admins only).
Direction then comes from whether each record's addresses are internal:
private, link-local, loopback, multicast, and broadcast addresses, and
[subnet labels](subnet-labels.md) marked **Internal network**, the most
specific network deciding; traffic to or from the address the device exports
from is router traffic. Capture on the LAN side, so records carry internal
hosts' addresses rather than the router's public one.
LAN hosts with public addresses, such as IPv6 addresses from the prefix your
provider delegates, count as external until a subnet label marked internal
covers them, so their traffic shows up as *transit*; the device's health
card [suggests those prefixes](devices.md#suggested-internal-networks) and
adds one as an internal network in one click.
Only the **Ignore** role still applies, and the device's health no longer
asks for roles or a WAN interface. When a device's type has a guide that
recommends it, the tab suggests the switch. Like roles, the setting applies
to historical reports too. See
[Counting each conversation once](architecture.md#direction-from-addresses).

## Discovering and naming interfaces

Exporters report interfaces by their numeric SNMP `ifIndex`. Eddymeter adds
each interface to the device's page within about a minute of its first flows
(interface `0` represents the device itself and is not listed).

You can name interfaces in two ways:

- **By hand:** Open **Devices**, select a device, go to **Interfaces**, and
  type a name (up to 64 characters, unique per device, not digits-only or
  `router`). Press Enter or click away to save.
- **Automatically via SNMP:** Enable [SNMP polling](snmp.md) so Eddymeter
  reads `ifName`, `ifAlias` (description), and port speed—showing names like
  `ether1 – ISP uplink`. Any manual name you type always overrides SNMP.

## Suggested roles

Eddymeter automatically suggests a role for each interface—and applies it
immediately so reports work right away—marking it **Suggested** until an admin
confirms or changes it.

Suggestions come from two signals:

1. **Interface names and SNMP descriptions** — keywords like `wan`, `isp`,
   `uplink`, `pppoe`, or `lte` suggest **WAN**; words like `lan`, `bridge`,
   `vlan`, `guest`, `office`, `wifi`, or `iot` suggest **LAN**.
2. **Traffic patterns** — if an interface has no helpful name, Eddymeter
   checks whether its IPv4 traffic mostly talks to public addresses (**WAN**)
   or private RFC 1918 / CGNAT addresses (**LAN**).

> **Tip:** If a LAN uses public IPv4 addresses (such as a routed ISP block),
> traffic heuristics may suggest WAN—double-check suggestions before accepting.

<details>
<summary>How traffic-based role suggestions are calculated</summary>

For each flow, Eddymeter checks the far-side IPv4 address (source for incoming
traffic, post-NAT destination for outgoing traffic). Once an interface has at
least 50 IPv4 flows, 80%+ public bytes suggests **WAN** and 80%+ private bytes
suggests **LAN** (RFC 1918, `100.64.0.0/10`, link-local, loopback). A
suggestion holds as long as the share stays at or above 60% to avoid flapping.
IPv6 is excluded because LAN hosts commonly have public IPv6 addresses.

</details>

## Confirming and changing roles

On a device's **Interfaces** tab (admins only):

- Click **Accept** on one interface, or **Accept all suggestions** to confirm
  every active interface at once.
- Pick a role manually from the **Role** dropdown—manual choices are never
  overwritten by suggestions. Choose **Use suggestion** (or **Clear role**) to
  hand it back.

Unused ports discovered via SNMP (with no flow traffic) don't trigger missing-role
warnings.
