# Filter language

Filters choose which flow records a report includes. You can build a filter
with the filter builder on the Explore page or type it as text; both edit the
same filter, so you can switch between them at any time.

```
direction = outbound and internal.subnet = "Accounting" and service in (https, dns)
```

The time range, the grouping, and the metric are separate controls; a filter
only decides which records count.

## Quick examples

| Question | Filter |
|---|---|
| Who uses our internet bandwidth? (group by internal host) | `direction in (outbound, inbound)` |
| What is Accounting's traffic going to? (group by remote AS) | `internal.subnet = "Accounting" and direction in (outbound, inbound)` |
| Everything one laptop did | `internal.host = 10.0.20.15` |
| Any traffic touching an address | `addr = 203.0.113.5` |
| Traffic with a country | `remote.country = CN` or `remote.country in ("Russia", "North Korea", Iran)` |
| Internet use, excluding guest Wi-Fi | `direction in (outbound, inbound) and internal.subnet != "Guest WiFi"` |
| DNS that bypasses our resolver | `direction = outbound and service in (dns, dot)` |
| Traffic to Microsoft | `remote.as contains "microsoft"` |
| Streaming video | `remote.as in ("Netflix", "Google") and direction = inbound` |
| Big uploads | `direction = outbound and bytes > 500M` |
| Who reaches an exposed server from the internet? | `direction = inbound and internal.host = 10.0.30.5 and service in (https, rdp)` |
| Remote desktop from anywhere | `service = rdp` |
| Traffic to or from the router itself | `direction = router` |
| Interfaces that still need a role | `direction = unknown` |
| Hosts without a subnet label | `direction = outbound and internal.subnet = none` |
| Camera VLAN talking to other VLANs | `direction = internal and src.subnet = "Cameras" and dst.subnet != "Cameras"` |
| One WAN link's load | `device = "Main Router" and if = "ether1"` |
| VoIP: SIP signaling or an RTP port range | `service = sip or (protocol = udp and dst.port >= 10000 and dst.port <= 20000)` |
| IPv6 adoption | `ip.version = 6` |
| Possible inbound scans | `direction = inbound and protocol = tcp and tcp.flags = syn` |

## Syntax

### Conditions

A condition compares a field with a value:

```
src.port = 443
remote.country != US
dst.port in (80, 443, 8080)
remote.as contains "cloud"
src.addr within 10.0.0.0/8
bytes > 100M
```

Field names and keywords are case-insensitive (`SRC.PORT`, `AND`, and
`Not In` all work); Eddymeter shows them in lower case.

### Operators

| Operator | Meaning | Example |
|---|---|---|
| `=`, `!=` | is, is not | `protocol = tcp` |
| `in`, `not in` | is one of, is not one of; takes a list in parentheses | `service in (https, dns)` |
| `>`, `<`, `>=`, `<=` | greater or less than, for numbers | `dst.port >= 1024` |
| `contains`, `not contains` | the current name contains the text, ignoring case | `remote.as contains google` |
| `within`, `not within` | the address is inside a network, a subnet label, or a list of them | `src.addr within (10.0.0.0/8, "Guest WiFi")` |

Each field accepts only the operators that make sense for it; the field
reference below lists them. The negated operators (`!=`, `not in`,
`not contains`, `not within`) are exactly the opposite of the positive ones,
so a record without a value is included: `src.subnet != "Guest WiFi"` keeps
addresses that have no subnet label.

### Combining conditions

Use `and`, `or`, `not`, and parentheses:

```
direction = outbound and (service = https or service = dns)
not (protocol = tcp or protocol = udp)
```

`not` binds tightest, then `and`, then `or`, so `a or b and c` means
`a or (b and c)`. When Eddymeter writes a filter back out, it always adds
parentheses around an `and` inside an `or`, so you never have to remember
this.

There is no implicit `and`: `src.port = 80 dst.port = 443` is an error.
Symbols such as `&&`, `||`, `!`, `==`, and `<>` aren't accepted; the error
message names the word to use instead.

### Values

Values without spaces or special characters can be written as they are:
`tcp`, `US`, `ether1`, `10.0.0.0/8`, `fe80::1`, `00:11:22:33:44:55`,
`syn+ack`, `500M`. Anything else goes in double or single quotes:
`"Guest WiFi"`, `'Main Router'`. Inside quotes, write `\"`, `\'`, and `\\` for
a quote or a backslash. A keyword used as a name must be quoted, for example
`"in"`.

Lists are values in parentheses, separated by commas: `(80, 443)`. A trailing
comma is fine, and a list can have one value.

**`none` means "no value".** Use it to find records where something is
missing: `internal.subnet = none` (no subnet label), `remote.country = none`
(unknown country), `nat.dst.addr = none` (no post-NAT address). Quoted,
`"none"` is an ordinary name.

| Kind of value | Accepted forms |
|---|---|
| Number | Decimal digits. `bytes` and `packets` also take `k`, `M`, `G`, or `T` (powers of 1000): `100M` is 100,000,000. |
| IP address | IPv4 (`192.0.2.1`) or IPv6 in any standard form (`2001:db8::1`, `::ffff:192.0.2.1`). |
| Network | `address/length`, such as `10.0.0.0/8` or `2001:db8::/32`, with `within`. If host bits are set (`10.0.0.5/24`), Eddymeter reads it as the network (`10.0.0.0/24`) and tells you so. |
| MAC address | `aa:bb:cc:dd:ee:ff`, `aa-bb-cc-dd-ee-ff`, or `aabb.ccdd.eeff`, in any case. |
| Names | AS names, countries, services, protocols, devices, interfaces, and subnet labels, matched ignoring case and extra spaces. See [Names](#names). |

Limits: a filter can be up to 4,096 characters, with up to 200 conditions,
1,000 values in a list, and 32 levels of nesting.

## Fields

### Who and where

| Field | Meaning | Values | Operators |
|---|---|---|---|
| `direction` | Traffic direction, from the interface roles or the addresses (see [Direction](#direction-internal-host-and-remote-host)) | `outbound`, `inbound`, `internal`, `router`, `transit`, `ignored`, `unknown` | `=` `!=` `in` `not in` |
| `internal.host` | The endpoint inside your network; for inbound traffic through NAT, the real host behind it | IP address, `none`; network or label with `within` | `=` `!=` `in` `not in` `within` `not within` |
| `remote.host` | The other endpoint | as `internal.host` | as `internal.host` |
| `internal.subnet` | The subnet label of the internal host | subnet label, `none` | `=` `!=` `in` `not in` `contains` `not contains` |
| `remote.as` | The AS of the remote host | AS number (`13335` or `AS13335`), AS name | `=` `!=` `in` `not in` `>` `<` `>=` `<=` `contains` `not contains` |
| `remote.country` | The country of the remote host | country code or English name, `none` | `=` `!=` `in` `not in` |
| `service` | The service side of the conversation: the port with a registered service, else the lower port; 0 for protocols without ports | port number or service name | `=` `!=` `in` `not in` `>` `<` `>=` `<=` |
| `protocol` | IP protocol | number or name (`tcp`, `udp`, `icmp`, `icmpv6`, `gre`, …) | `=` `!=` `in` `not in` |
| `ip.version` | IP version | `4`, `6` | `=` `!=` `in` `not in` |

### Devices and interfaces

| Field | Meaning | Values | Operators |
|---|---|---|---|
| `device` | The device that exported the flow | device name or exporter address | `=` `!=` `in` `not in` `contains` `not contains` |
| `in.if`, `out.if` | Input and output interface | interface name or description, `"Device/interface"`, ifIndex number, `router` (the device itself) | `=` `!=` `in` `not in` `contains` `not contains` |
| `in.role`, `out.role` | Role of the input or output interface | `lan`, `wan`, `ignore`, `router` (the device itself), `unassigned` | `=` `!=` `in` `not in` |

### Packet fields

Each has a source (`src.`) and a destination (`dst.`) form, plus an
[either-side](#either-side-fields) form without a prefix.

| Fields | Meaning | Values | Operators |
|---|---|---|---|
| `src.addr`, `dst.addr`, `addr` | Address as received | IP address; network or label with `within` | `=` `!=` `in` `not in` `within` `not within` |
| `src.port`, `dst.port`, `port` | Port as received | port number or service name | `=` `!=` `in` `not in` `>` `<` `>=` `<=` (not `port`) |
| `src.as`, `dst.as`, `as` | AS of the address | AS number or name | `=` `!=` `in` `not in` `>` `<` `>=` `<=` (not `as`) `contains` `not contains` |
| `src.country`, `dst.country`, `country` | Country of the address | country code or name, `none` (not `country`) | `=` `!=` `in` `not in` |
| `src.subnet`, `dst.subnet`, `subnet` | Most specific subnet label covering the address | subnet label, `none` (not `subnet`) | `=` `!=` `in` `not in` `contains` `not contains` |
| `src.vlan`, `dst.vlan`, `vlan` | VLAN ID | 0-4095, `none` (not `vlan`) | `=` `!=` `in` `not in` `>` `<` `>=` `<=` (not `vlan`) |
| `src.mac`, `dst.mac`, `mac` | MAC address | MAC address | `=` `!=` `in` `not in` |
| `nat.src.addr`, `nat.dst.addr` | Address after NAT, when the exporter reports it | IP address, `none`; network or label with `within` | `=` `!=` `in` `not in` `within` `not within` |
| `nat.src.port`, `nat.dst.port` | Port after NAT (0 when not reported) | port number or service name | `=` `!=` `in` `not in` `>` `<` `>=` `<=` |
| `if` | Either interface ([either side](#either-side-fields) of `in.if` and `out.if`) | as `in.if` | `=` `!=` `in` `not in` `contains` `not contains` |
| `tcp.flags` | TCP flags seen in the flow | flag names `fin`, `syn`, `rst`, `psh`, `ack`, `urg`, `ece`, `cwr` joined with `+`, or a number | `=` `!=` `contains` `not contains` |
| `bytes`, `packets` | Size of one flow record, already scaled by the sampling rate | number, with `k`, `M`, `G`, or `T` | `=` `!=` `in` `not in` `>` `<` `>=` `<=` |

`tcp.flags = syn` means SYN and no other flag; `tcp.flags contains rst` means
RST is among the flags.

`src.subnet` and `within` answer different questions. With the labels
"Office" for `10.0.0.0/8` and "Accounting" for `10.0.20.0/24`, the address
`10.0.20.15` has `src.subnet = "Accounting"` (the most specific label), but
`src.addr within "Office"` is also true, because the address is inside
`10.0.0.0/8`. Use `subnet` for "which group is this host in" and `within` for
"is it inside this network".

### Either-side fields

The fields without a `src.` or `dst.` prefix (`addr`, `port`, `as`,
`country`, `subnet`, `vlan`, `mac`, and `if`) match if **any** side matches.
`addr` and `port` also check the post-NAT address and port, so `addr =
203.0.113.5` finds a host whether it appears before or after NAT.

Negated operators mean **no** side matches: `addr != 10.0.20.15` keeps only
records where that address appears nowhere. Comparisons such as `port > 1024`
aren't allowed, because they almost always match; use `src.port` or
`dst.port`. Either-side fields can't be used to group reports; group by
`internal.host` or `remote.host` instead.

## Direction, internal host, and remote host

Every interface has a role: `lan`, `wan`, or `ignore`. Eddymeter derives
each record's direction from the roles of its input and output interfaces,
checking these rules in order:

1. The record involves the device itself (input or output ifIndex 0):
   **router**.
2. Either interface has the role `ignore`: **ignored**.
3. Either interface has no role yet: **unknown**.
4. Otherwise:

   | Input role | Output role | Direction |
   |---|---|---|
   | `lan` | `lan` | **internal** |
   | `lan` | `wan` | **outbound** |
   | `wan` | `lan` | **inbound** |
   | `wan` | `wan` | **transit** |

So every record has exactly one direction, and records on interfaces without
a role are easy to find with `direction = unknown`.

A device set to derive direction from addresses (see
[Interfaces and roles](interfaces.md#direction-from-addresses)) uses
addresses instead: a record on an interface marked `ignore` is **ignored**, a
record to or from the device's own address is **router**, and otherwise an
internal source and external destination is **outbound**, the reverse
**inbound**, both internal **internal**, and both external **transit**. The
destination is the one after NAT if the exporter reports it. Internal
addresses are private (RFC 1918, `fc00::/7`), link-local, loopback,
multicast, and broadcast addresses, and subnet labels marked internal; the
most specific network decides. Such a device has no **unknown** records, and the
internal host is the internal side, as in the table below.

`internal.host` is the endpoint on the inside of the conversation and
`remote.host` the other one:

| Direction | `internal.host` | `remote.host` |
|---|---|---|
| outbound | source | destination |
| inbound | destination after NAT (the real host), else the destination | source |
| internal | source (the sender) | destination |
| router, from the LAN to the device | source | destination (the device) |
| router, from the device to the LAN | destination | source (the device) |
| router, from the internet to the device | destination (the device) | source |
| router, from the device to the internet | source (the device) | destination |
| anything else | `none` | `none` |

From the LAN's point of view the router is remote; from the internet's point
of view it is internal. Because `internal.host` covers both directions,
"how much did this laptop use?" is just `internal.host = 10.0.20.15`, even
when inbound traffic passes through NAT.

`internal.subnet`, `remote.as`, and `remote.country` follow the same sides.

Roles, direction settings, and names are looked up when a report runs, so
fixing an interface role, a device's direction setting, or a subnet label also
fixes reports about the past.

## Names

| Kind | What works |
|---|---|
| AS | Numbers (`13335`, `AS13335`) or names (`"Cloudflare"`). Several AS numbers often share one name; a name matches all of them, and Eddymeter says how many. For partial names, use `contains`. |
| Country | Two-letter ISO codes (`US`, `DE`), English names (`"United States"`), and common aliases (`USA`, `UK`, `Russia`, `South Korea`). |
| Service | Port numbers and registered service names (`https`, `domain`), plus a few common short names: `dns`, `dot`, `rdp`, `smb`, `ntp`, `http`, `https`, `ssh`, `dhcp`, `snmp`, `syslog`, `sip`, `ike`, `mdns`. A name with several ports, such as `sip` (5060 and 5061), matches all of them. |
| Protocol | Numbers or names (`tcp`, `udp`, `icmp`, `icmpv6`, `gre`, `esp`, …). |
| Device | The device's name or its exporter address. |
| Interface | The interface name (`ether1`) or description (`"ISP Uplink"`), on every device. An interface name that exists on several devices matches all of them; to pick one, write `"Main Router/ether1"` or add `device = …`. A number is an ifIndex; `router` is the device itself. |
| Subnet label | The label's name. A label can cover several networks, IPv4 and IPv6; it matches all of them. |

Names are matched ignoring letter case and extra spaces. Anything Eddymeter
displays can be pasted back into a filter, such as `"AS13335 Cloudflare"`,
`"443 (HTTPS)"`, `"ether1 – ISP Uplink"`, or `"10.0.20.15 (Accounting)"`.
A number is always a number, never a name.

An unknown name is always an error, never a filter that silently matches
nothing, and the error suggests close matches.

### Saved filters and renaming

Saved views store devices, interfaces, and subnet labels by their identity,
not their name, so renaming one updates how a saved filter is shown without
changing what it matches. If something a saved filter uses is deleted, the
filter shows it as `#deleted …` and asks you to fix that condition. AS
names, countries, services, and protocols are looked up again each time a
report runs.

A filter in an Explore page link is the filter text itself, so links are
readable and can be edited by hand.

## Errors and notices

Errors are underlined where they occur, with a message and, where possible,
a one-click fix. Some examples:

| Filter | Message |
|---|---|
| `src.port = 80 dst.port = 443` | Expected `and` or `or` before `dst.port`. |
| `scr.addr = 10.0.0.1` | Unknown field `scr.addr`. Did you mean `src.addr`? |
| `src.country > US` | `>` can't be used with Source country. Use `=`, `!=`, `in`, or `not in`. |
| `dst.port = (80, 443)` | Use `in` to compare with a list. |
| `src.addr = 10.0.0.0/24` | `10.0.0.0/24` is a network. Use `within` to match addresses in it. |
| `dst.port = 70000` | Port must be between 0 and 65535. |
| `remote.country = Germeny` | Unknown country "Germeny". Did you mean Germany (DE)? |
| `a == 1` | Use `=` instead of `==`. |

Notices don't stop a filter from running. They tell you, for example, that a
name matched several ASes, that an interface name exists on several devices,
that a network was normalized, or that `nat.dst.addr` is never set for IPv6
traffic.

Some fields need individual flow records, which are kept for a shorter time
than hourly totals: client and post-NAT ports (`src.port`, `dst.port`,
`port`, `nat.src.port`, `nat.dst.port`), `tcp.flags`, MAC addresses, and the
per-record `bytes` and `packets`. A report that uses one of them reads flow
records whatever its time range; every other field also works on hourly
totals. The field catalog's `rollup` flag says which is which. See
[Explore](explore.md#resolution).
