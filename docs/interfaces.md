# Interfaces and roles

Flowalyzer works out which way traffic goes, outbound to the internet,
inbound from it, between internal networks, or to the router itself, from
the **role** of each interface a flow crosses. Every interface of an
approved device should have one:

| Role | Meaning |
|---|---|
| **WAN** | Faces the internet or another outside network. |
| **LAN** | Faces an internal network: a bridge, a VLAN, a guest network. |
| **Ignore** | Its traffic is left out, for example a management or tunnel interface. |

An interface without a role is **unassigned**. Its traffic is still stored
but gets the direction *unknown*, so totals by direction are incomplete
until every interface has a role.

Roles are applied when a report runs, not when traffic is stored. Fixing a
role fixes past reports too.

## Where interfaces come from

Most exporters, MikroTik RouterOS among them, identify interfaces in flows
only by number: the SNMP `ifIndex`. Flowalyzer discovers each device's
interfaces from the numbers in its flows, so an interface appears on the
device's page within about a minute of the first flows that cross it.
Interface `0` means the device itself (traffic to or from the router) and is
not listed.

Flowalyzer saves what it has seen every 30 seconds: when each interface was
first and last seen, and how much traffic crossed it, in either direction.

## Names

Give interfaces names so reports say "ISP uplink" instead of "interface 2".
Open **Devices**, select a device, and type a name in the **Name** column;
it saves when you leave the field or press Enter (Escape restores the saved
name). Clear the field to remove a name.

- Names are unique per device, ignoring letter case. Two devices can each
  have an interface named "WAN".
- Up to 64 characters.
- A name can't be only digits, or `router`: filters read numbers as
  interface numbers and `router` as the device itself.

Flowalyzer can also read names from the device over
[SNMP](snmp.md): the interface name (`ifName`), its description (`ifAlias`),
and its speed. A name you type always takes precedence over one read from
the device; without one, the interface shows its SNMP name, and reports add
the description, as in "ether1 – ISP uplink". Interfaces found by SNMP are
listed even before they carry flows.

## Suggested roles

Flowalyzer suggests a role for each interface and applies it right away, so
directions work before anyone confirms them. A suggested role is marked
**Suggested**, with the reason, until an admin confirms or changes it.

Suggestions come from two places, in this order:

1. **The interface's names**: the name you gave it, then its SNMP
   description (`ifAlias`), then its SNMP name (`ifName`). A name
   containing a WAN word, such as `wan`, `isp`, `uplink`, `upstream`,
   `internet`, `pppoe`, `lte`, or `dsl`, suggests WAN. One containing a LAN word, such as `lan`, `bridge`, `vlan`,
   `guest`, `office`, `wifi`, or `iot`, suggests LAN. Whole words count, so
   `vlan20` and `pppoe-out1` match but `swan` doesn't. The words `wan` and
   `lan` beat the others, so `vlan-wan` is WAN. A name with words of both
   roles suggests nothing.
2. **The interface's traffic**, which works without names. For each flow,
   Flowalyzer looks at the address on the far side of the interface: the
   source of traffic arriving on it, and the destination (after NAT) of
   traffic leaving through it. If at least 80% of the IPv4 bytes are to or
   from public addresses, the interface is probably a WAN; if at least 80%
   are to or from private addresses, a LAN. For example: *Suggested: WAN
   (92% of IPv4 traffic on this interface is to or from public addresses)*.
   - Private addresses are the RFC 1918 ranges (`10.0.0.0/8`,
     `172.16.0.0/12`, `192.168.0.0/16`), shared address space used by
     carrier-grade NAT (`100.64.0.0/10`), link-local, and loopback.
   - An interface needs at least 50 such flows before its traffic suggests
     anything.
   - Once suggested, a role stays while the share stays at 60% or more, so
     an interface near the 80% mark doesn't switch back and forth.
   - IPv6 is not used: hosts on a LAN usually have public IPv6 addresses
     too, so the address type doesn't tell the two sides apart.

An interface on a LAN with public IPv4 addresses (for example, a block your
ISP routes to you) can look like a WAN. Check the suggestions before you
accept them.

## Confirming and changing roles

On a device's page:

- **Accept** confirms one suggestion.
- **Accept all suggestions** confirms every suggestion of the device's
  interfaces that have carried traffic.
- The **Role** selector sets a role yourself. A role you set is never
  changed by a suggestion. To hand an interface back to the suggestions,
  choose **Use suggestion** (or **Clear role** when there is no suggestion).

While an approved device has an interface without a confirmed role, its page
says *Totals may be wrong until every interface has a role*, and the Devices
page shows how many of its interfaces need one. Interfaces that haven't
carried traffic, such as unused ports found by SNMP, don't count.

Everyone who can sign in can see interfaces and roles; only admins can
change them.
