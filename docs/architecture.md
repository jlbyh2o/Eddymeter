# Architecture

Eddymeter collects flow data (NetFlow v5/v9, IPFIX, and sFlow) from routers
and switches and turns it into fast, readable reports. It is built for typical
business networks and runs as a small set of containers on a single machine.

## Design principles

- **Easy to run.** `docker compose up`, then a setup wizard in the browser. No
  config files to edit.
- **Everything in the UI.** Devices, names, retention, ports, users, and data
  sources are all managed from the web interface.
- **Friendly names everywhere.** Reports and filters use names like
  "AS13335 Cloudflare", "ether1 – ISP Uplink", or "Accounting" instead of raw
  numbers and addresses.
- **Count each conversation once.** Routers that export on several interfaces
  report the same traffic more than once; Eddymeter accounts for this by
  design rather than leaving it to the user.

## Components

```
  Routers / switches                       Browser
  (NetFlow v5/v9, IPFIX, sFlow)               │ HTTPS
          │ UDP                               │
          ▼                                   ▼
 ┌──────────────────────── eddymeter (Go, one binary) ─────────────────────┐
 │                                                                          │
 │  Collector ──► Decoder ──► Device gate ──► Enricher ──► Batch writer ────┼──► ClickHouse
 │                                                                          │    (flow records)
 │  SNMP poller (optional) ─┐                                               │
 │  Reference data updater ─┼──► PostgreSQL ◄── API + auth ◄── Embedded UI  │
 │                          │    (app data)          │                      │
 │  Name sync ──────────────┴────────────────────────┼──────────────────────┼──► ClickHouse
 │                     Query engine (filter → SQL) ──┘                      │    (name tables)
 └──────────────────────────────────────────────────────────────────────────┘
```

Eddymeter is a single Go binary with the web UI embedded. It contains these
components:

- **Collector:** UDP listeners. The protocol version is detected per packet,
  so a single port accepts NetFlow v5, v9, IPFIX, and sFlow v5.
  - Packets go from the sockets to a few decode workers through bounded
    queues. All packets from one exporter go to the same worker, in order.
    If decoding falls behind, packets are dropped and counted rather than
    using unbounded memory.
  - Per exporter, it counts packets, bytes, records, decode errors,
    unsupported packets, template misses, and drops, and keeps a smoothed
    packet rate.
  - A configured port that can't be opened at startup, for example because
    another program holds it, doesn't stop Eddymeter: the collector starts
    with the ports that work and remembers why the others failed. Such a
    port doesn't block later changes to the port lists, and each save of the
    collection settings tries it again. A newly added port that can't be
    opened is rejected, and the old ports stay open.
- **Decoder:** decodes flow packets, using the GoFlow2 library for NetFlow
  and IPFIX.
  - It caches v9 and IPFIX templates per exporter and observation domain,
    and honors IPFIX template withdrawals.
  - Data that arrives before its template, for example after a restart, is
    kept for up to two minutes, within a size limit, and decoded when the
    template arrives.
  - Flow times are converted to absolute UTC times, whether the exporter
    sends absolute times or times relative to its uptime.
  - Byte and packet counts are stored as reported, along with the sampling
    rate (from the record, options data, or the NetFlow v5 header).
  - sFlow v5 has its own small decoder, which reads flow samples in place
    and skips counter samples and unknown structures, as the sFlow
    specification requires. Each flow sample becomes one record: the
    sampled packet's header gives the addresses, ports, protocol, TCP
    flags, VLAN, and MAC addresses, and its frame length is the byte count,
    scaled by the sampling rate like any sampled record. See
    [sFlow switches](exporters/sflow.md).
- **Device gate:** exporters are identified by source IP, for every
  protocol (for sFlow, not by the agent address in the datagram).
  - A new exporter appears on the Devices page as *pending*, with its
    address, export protocol, and packet rate, within a few seconds of its
    first flows. Its flows are discarded until an admin approves it and gives
    it a name. An admin can instead *ignore* it, which keeps discarding its
    flows without listing it as waiting.
  - Approved devices get a numeric ID that is stored with each of their
    flows; names are looked up at query time, so renaming a device renames
    it in every report, past flows included. IDs are never reused.
  - The gate checks an in-memory copy of each device's status, so it never
    waits on the database. Approving, ignoring, or deleting a device takes
    effect immediately.
  - Each device's last-seen time, packet rate, and flow rate are saved every
    30 seconds. Each device's page also shows the collector's live counters,
    such as decode errors, with the latest error message.
  - **Device health.** Each approved device has a status (OK, Warning, or
    Not receiving) on the Devices page, and a health card on its page: the
    live counters, its flow rate over the last 24 hours (counted from the
    flows table, so it survives restarts), the sampling rates seen, and
    counting hints. The hints come from a few bounded ClickHouse queries
    over the last hour of every approved device's traffic (the hourly
    rollup for per-interface totals, a hash-sampled scan of raw records for
    duplicates, and for devices that derive direction from addresses, a
    scan of their transit records grouped by IPv6 /64), run at most once a
    minute and cached; interface roles, subnet labels, and dismissed
    suggestions are applied when a report is built, so setting a role or
    adding a label clears its hint right away. See
    [Devices](devices.md#device-health).
  - Deleting a device forgets it; if it is still sending, it comes back as a
    new pending device.
  - This keeps setup simple without accepting data from anything on the
    network.
  - **Device guides.** The Devices page shows what to point an exporter at:
    this server's addresses (from its network interfaces, best guess first)
    and the UDP ports the collector actually listens on; ports that couldn't
    be opened are listed with the reason instead of offered. The admin picks
    a device type, and its guide shows how to set up export, check it, undo
    it, and turn on SNMP, with the address and port filled in. Guides live
    in a registry in the web UI (`web/src/lib/device-guides`, one file per
    device type, grouped as routers and firewalls, switches, or generic).
    A guide is either steps for a web interface, which are plain data, or a
    command-line script, which `internal/setuphelp` writes on the server
    (one `Guide` per device type, served at
    `/api/exporter-setup/scripts/{id}` and, for SNMP, `.../{id}/snmp`) and
    tests against golden files and the guide's docs page. Each guide shows
    how well it is verified: tested on hardware, tested in a virtual
    machine, or based on vendor documentation and untested. A device's
    page shows the guide for the type an admin set (stored as its vendor
    hint), or else the generic NetFlow/IPFIX or sFlow guide for the protocol
    it exports. For a device without a type, it suggests the type of the
    vendor detected over SNMP (below); it never sets one by itself.
    Eddymeter doesn't detect the vendor from flow data, because IPFIX
    carries nothing that reliably identifies it. See
    [Adding a device guide](adding-a-device-guide.md).
- **Enricher:** adds facts that are true at the time of the flow: AS number
  and country for each address, and scaling by sampling rate (a record
  sampled 1 in 100 is stored with 100 times its bytes and packets).
- **Interface discovery:** most exporters identify interfaces in flows only
  by number (the SNMP `ifIndex`), so Eddymeter discovers each device's
  interfaces from its flows. It counts the traffic on each interface in
  memory and saves the counts every 30 seconds, so it adds no database work
  per flow. See [Interfaces and roles](interfaces.md).
- **Batch writer:** bulk-inserts flows into ClickHouse about once a second,
  or sooner when a batch fills up. Memory use stays bounded if the database
  falls behind: the writer holds a limited number of records, briefly slows
  the collector when that limit is reached, and then drops and counts records
  rather than buffering without limit. Failed inserts are retried with
  backoff, without ever storing a batch twice, and pending records are
  written on shutdown.
- **SNMP poller (optional):** reads interface names, descriptions, and speeds
  (`ifName`, `ifAlias`, and `ifHighSpeed` from IF-MIB) from devices that
  have SNMP v2c or v3 settings, every 15 minutes and a few devices at a
  time, using the gosnmp library (`internal/snmp`). Interfaces it finds are
  added to the device's interfaces; names an admin gave always win, and
  roles an admin set are never changed. Each poll also reads `sysObjectID`
  and `sysDescr`, which one table (`internal/snmp/vendors.go`) maps to a
  vendor name and, where there is one, its device guide. SNMP is never
  required; names can be entered by hand. See [SNMP polling](snmp.md).
- **Reference data updater:** downloads AS and country databases and the IANA
  service-name and protocol registries when internet access is available
  (see [Reference data](#reference-data)).
- **Update check:** about once a day, while the **Check for updates**
  setting is on, asks GitHub's latest-release API whether a newer stable
  release is out, and remembers the answer in memory. Admins see a notice
  with the upgrade command; nothing is ever downloaded or installed. It
  sends the ETag of the last answer, so an unchanged release costs GitHub
  almost nothing, and skips development builds (see
  [Settings](settings.md#updates)).
- **Name sync:** copies device, interface, subnet label, and AS names into
  ClickHouse dictionaries that queries read (see
  [Names are resolved at query time](#names-are-resolved-at-query-time)).
- **Query engine:** turns filters into parameterized ClickHouse SQL and picks
  raw or rolled-up data depending on the time range. The Explore reports
  (`internal/explore`) build on it: a time series and a top-N table per
  request, with limits on run time, memory, and the number of groups (see
  [Explore](explore.md)). CSV export (`internal/export`) writes a report's
  table, or streams the matching flow records straight from ClickHouse to the
  download, up to a row cap (see [Export](explore.md#export)).
- **Saved views** (`internal/savedviews`): named Explore views, personal or
  shared, stored in PostgreSQL as versioned JSON of the page's URL state (see
  [Saved views](explore.md#saved-views)).
- **Audit log** (`internal/audit`): records sign-ins and configuration
  changes in PostgreSQL, with the user, client address, a stable action
  code, and a summary that never contains secrets. API handlers record a
  change with one call after it succeeds; the recorder travels in the
  request context, and a failure to record is logged, not returned. Entries
  past the retention setting are deleted hourly (see
  [Audit log](audit-log.md)).
- **API and UI:** a JSON API with session authentication, and a React
  single-page app. The home dashboard is a set of ordinary Explore reports
  that the app runs in parallel, so it needs no API of its own (see
  [Dashboard](dashboard.md)).

## Storage

Eddymeter uses two databases, each for the kind of data it handles best.

| | PostgreSQL | ClickHouse |
|---|---|---|
| Holds | Users, settings, devices, interfaces, subnet labels, saved views, the audit log | Flow records and hourly rollups |
| Size | Small | Billions of rows |
| Pattern | Reads and edits with transactions | Continuous inserts, large aggregations |

ClickHouse is a columnar database. Its compression keeps flow data roughly an
order of magnitude smaller than in a row-oriented database. It can filter and
aggregate billions of rows in about a second, which is what makes ad-hoc
filtering feel instant.

Eddymeter fully manages its ClickHouse schema, migrations, retention, and
rollups. Users never need to write ClickHouse SQL.

Retention is set in the UI ([Settings](settings.md#data-retention)). The
defaults are 30 days of individual flow records, up to a maximum of 365, and
1 year of hourly rollups, up to 10 years; ClickHouse removes expired data
automatically, a whole day (flow records) or month (rollups) at a time.

Individual flow records live in the `flows` table, partitioned by day and
sorted by device, time, and interface pair, which suits reports over a time
range broken down by device and traffic direction. Addresses are stored as
IPv6, with IPv4 addresses IPv4-mapped (`::ffff:192.0.2.1`), and `::` means
"not present" (for example, when an exporter sends no post-NAT addresses).
Byte and packet counts are stored already scaled by the sampling rate.
Each record also stores its service port, the service side of the
conversation (the port with a registered service, else the lower port), so
raw and hourly reports group by service the same way.

The hourly rollup lives in the `flows_hourly` table, a `SummingMergeTree`
that a materialized view fills from every insert into `flows`, so it is as
current as the raw records. It keeps the hour, device, input and output
interface, addresses as received and post-NAT, service port, protocol, AS
numbers, countries, and VLANs, and sums bytes, packets, and the number of
flow records. It drops client and post-NAT ports, TCP flags, MAC addresses,
per-flow timing, the sampling rate, and the exporter address; most rows of a
busy network differ only in the client port, so this cuts the row count by
an order of magnitude while still answering "which hosts" over long ranges.
The kept columns have the same names as in `flows`, so derived fields
(direction, interface roles, internal and remote host, subnet labels) are
computed from them at query time exactly as on raw records. When the rollup
is first created, a migration fills it from the flow records already
stored.

Reports choose a resolution per request: the rollup for ranges longer than
48 hours or starting before the oldest raw record kept, unless the filter or
grouping uses a field the rollup lacks, in which case they read raw records
(see [Explore](explore.md#resolution)).

## Names are resolved at query time

Flow records store identifiers: device ID, interface index, addresses, AS
number, and country code. Friendly names are looked up when a report runs,
from small name tables that Eddymeter keeps in sync between PostgreSQL and
ClickHouse.

As a result, naming things later applies to historical data. If you label
`10.0.20.0/24` as "Accounting" today, last month's reports say "Accounting"
too.

AS number and country are stored with each flow because they record a
historical fact: who held an address at the time. AS names are looked up at
query time like everything else.

Things people name (devices, interfaces, and subnet labels) have stable IDs,
and saved filters refer to those IDs, so renaming something changes how a
filter is shown but not what it matches.

[Subnet labels](subnet-labels.md) are an example. Each label owns one or more
IPv4 or IPv6 networks, and an address gets the label of the most specific
network that contains it. The service keeps every label in memory, with a
longest-prefix-match index for lookups, and replaces that copy after each
change. A copy in ClickHouse, as an `IP_TRIE` dictionary, lets reports label
addresses inside a query.

Queries read these names from five ClickHouse dictionaries, so directions,
internal hosts, and subnet labels are computed per query rather than stored:

| Dictionary | Holds |
|---|---|
| `dict_devices` | Names of approved devices, kept if a device is later ignored |
| `dict_interfaces` | Interface names, descriptions, and roles (including suggested roles) |
| `dict_subnets` | Subnet label networks, IPv4 and IPv6, for longest-prefix match |
| `dict_labels` | Subnet label names |
| `dict_as_names` | AS organization names from the reference data |

The name sync keeps them current. ClickHouse never connects to PostgreSQL,
which stays private, with its credentials in one place: Eddymeter copies
each set of names from its in-memory copy into a ClickHouse table
(`names_devices`, `names_interfaces`, and so on) and reloads the dictionary
that reads it. It copies everything at startup and again within about a
second of a change, such as a rename, a new label, or the monthly AS
database. Each copy fills a staging table and swaps it in with `EXCHANGE
TABLES`, so a dictionary never reads a half-written table. If ClickHouse is
unavailable, the sync retries with backoff, and queries keep the names of
the last successful copy.

Eddymeter creates the dictionaries itself at startup rather than in a
migration, because a dictionary that reads a ClickHouse table must name the
user and password it connects with; ClickHouse hides the password from
`SHOW CREATE`.

## Reference data

Eddymeter uses public reference data to describe addresses and ports:

| Data | Source | Updated |
|---|---|---|
| AS number and organization of each address | [DB-IP](https://db-ip.com) IP to ASN Lite by default, or MaxMind GeoLite ASN, IPinfo Lite, or IP2Location ASN LITE | Monthly (DB-IP), twice a week (MaxMind), daily (IPinfo), on the 1st and 15th (IP2Location) |
| Country of each address | DB-IP IP to Country Lite by default, or MaxMind GeoLite Country, IPinfo Lite, or IP2Location LITE DB1 | The same |
| Service names for ports (443 → HTTPS) and protocol names (6 → TCP) | IANA registries | Built in; refreshed monthly |

Admins choose the AS and country source in the settings and the setup
wizard; MaxMind needs an account ID and license key, IPinfo an access token,
and IP2Location a download token (see [Settings](settings.md#reference-data)).
All four publish MMDB files, read with the same reader: DB-IP, MaxMind, and
IP2Location as one AS file and one country file with the same record layout
(IP2Location's in a ZIP file), IPinfo as one file holding both, with AS
numbers written as text such as `AS13335`.

The reference data updater downloads the configured source's databases when
internet access is available, checks them, and stores them in the data
directory (`EDDYMETER_DATA_DIR`, by default `/var/lib/eddymeter`, a volume
in the Compose deployment), named after the source and release, such as
`geolite2-asn-2026-11-27.mmdb`. It looks for new releases on each source's
schedule: DB-IP's at the start of each month, MaxMind's daily by checking
the release date with a HEAD request (which doesn't count against MaxMind's
download limit), IPinfo's weekly by downloading the file and comparing
its build date, and IP2Location's once per release, a day after the 1st and
15th. IP2Location counts every request as a download and asks for few, so
its files are not downloaded again once the newest release is loaded or was
checked, and failures are retried after six hours at the soonest. A new release replaces the old one without a restart. The
status of each dataset, including the last update check, is kept in
PostgreSQL and shown on the Settings page, where an admin can also check for
updates at once.

Switching sources downloads the new source's files first. Only when all of
them have downloaded and checked out do they replace the data in use, so AS
and country data never come from a half-finished switch. A failed switch
keeps the old data in use, also after a restart, and the status says why.
Once the switch is complete, the old source's files are deleted. A new AS
database, whether from a monthly update or a switch, triggers the
dictionary sync, so AS names in reports follow it.

Internet access is optional:

- Without it, AS numbers and countries are recorded as unknown, and the UI
  says that the feature requires internet access. Flow collection is never
  affected.
- The IANA registries are built into Eddymeter, so service and protocol
  names work offline.
- If a download fails later, the previously downloaded data stays in use.

AS numbers and countries are looked up for public addresses only; private,
loopback, link-local, and multicast addresses are always unknown.

Each AS and country source requires attribution, so the UI shows the one
for the data in use at the bottom of every page: "IP Geolocation by DB-IP"
with a link to DB-IP ([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)),
MaxMind's "This product includes GeoLite Data created by MaxMind, available
from https://www.maxmind.com." ([GeoLite End User License Agreement](https://www.maxmind.com/en/geolite2/eula)),
"IP address data powered by IPinfo" with a link to IPinfo
([CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/)), or
IP2Location's "Eddymeter uses the IP2Location LITE database for IP
geolocation." and "Eddymeter uses the IP2Location ASN LITE database for
autonomous system lookup." with links to IP2Location (CC BY-SA 4.0). Each
install downloads the data itself, with the admin's own MaxMind, IPinfo, or
IP2Location account; Eddymeter doesn't redistribute it. The IANA registries are free to
use for any purpose.

Service and protocol names work in both directions: reports show "443
(HTTPS)" and "TCP", and filters accept names such as `https`, `dns`, or
`tcp` in any letter case.

## Counting each conversation once

Flow totals go wrong in a few common ways:

- **Multiple exporters:** when several devices see the same traffic (for
  example, a core switch exporting sFlow and an edge router exporting IPFIX),
  adding their records together counts that traffic more than once.
- **Per-interface exporters:** some exporters report a packet on each
  interface it crosses, or on both ingress and egress.
- **Mixing views:** totals that add internal traffic, traffic to the router
  itself, and internet traffic together don't answer "how much internet are
  we using?"
- **NAT:** on the WAN side, the internal host is hidden behind the router's
  public address unless the exporter reports post-NAT addresses.

Not every exporter has every problem. MikroTik RouterOS v7, for example,
reports each direction of a connection exactly once, with its input and
output interfaces and post-NAT addresses (see
[exporters/mikrotik-routeros.md](exporters/mikrotik-routeros.md)). sFlow
switches sample each packet once where it enters the switch (see
[exporters/sflow.md](exporters/sflow.md)).

Eddymeter handles these with **interface roles**:

1. **Assigning roles.** Each interface is marked `wan`, `lan`, or `ignore`.
   Eddymeter suggests roles from interface names and from the addresses
   seen on each interface, applies the suggestions, and marks them until an
   admin confirms them. Traffic on an interface without a role gets the
   direction *unknown*. See [Interfaces and roles](interfaces.md).
2. **Deriving direction.** From each record's input and output interface
   roles, Eddymeter derives a direction: **Outbound** (LAN → WAN),
   **Inbound** (WAN → LAN), **Internal** (LAN → LAN), **Router** (traffic
   to or from the device itself), or **Transit** (WAN → WAN). Records on an
   interface marked `ignore` are **Ignored**, and records on an interface
   without a role yet are **Unknown**, so every record lands somewhere
   visible.
3. **Identifying the internal host.** For traffic crossing the WAN, the
   internal host is the source of outbound records and the post-NAT
   destination of inbound records, so reports show real devices rather than
   the router's public address.
4. **Counting once.** By default, reports count each conversation once and
   label its direction, so internet, internal, and router traffic can be
   viewed separately or together; "internet usage" means the outbound and
   inbound directions. Records on interfaces marked `ignore` are left out
   unless **Include ignored interfaces** is on, which counts every record as
   exported, for troubleshooting.

Roles are applied at query time, so correcting a role corrects historical
reports.

### Direction from addresses

Some exporters don't report interfaces that make roles work: softflowd
captures on one interface and reports it as both the input and the output
interface, so every record looks internal, and VyOS records a packet as it
enters, before routing, so its output interface is 0 (VyOS 1.4 and 1.5) or
65535 (the rolling release) and roles can't place it. For these, a device's
**Direction from** setting (on its **Interfaces** tab) can be switched from
**Interface roles** (the default) to **Addresses**. Direction then comes from
whether a record's source and destination (post-NAT if the exporter reports
it) are **internal addresses**:

| Source | Destination | Direction | Internal host |
|---|---|---|---|
| internal | external | Outbound | source |
| external | internal | Inbound | destination |
| internal | internal | Internal | source |
| external | external | Transit | none |

A record to or from the device's own address (the address it exports from)
is **Router** traffic. Internal addresses are the private ranges (RFC 1918,
RFC 4193 `fc00::/7`), link-local, loopback, multicast, and broadcast
addresses, plus networks of [subnet labels](subnet-labels.md) marked
**Internal network**. The most specific network that contains an address
decides, so a business's public block can count as internal, and a label for
a remote site or service as external even if its addresses are private.
Interfaces marked `ignore` still leave their records out; other roles, and
missing ones, don't matter, so no record is *Unknown*.

Only the address the device exports from is known as the device's own. Have
the exporter capture on the LAN side, where records carry internal hosts'
addresses rather than the router's public address; the device guides say
how.

The setting is applied at query time like roles, so changing it also changes
historical reports.

To catch the problems roles can't fix on their own, each device's health
card checks its recent traffic for interfaces carrying traffic without a
role, a device with no WAN interface (both skipped for devices that derive
direction from addresses), conversations reported by two devices or twice by
one device, and sampling-rate changes. For devices that derive direction
from addresses, it also looks for public LAN prefixes whose traffic counts as
transit, such as a delegated IPv6 prefix no internal label covers, and
suggests adding them as internal networks. See
[Device health](devices.md#counting-checks).

## Filtering

Filters can be built visually, as chips such as *Source AS is Cloudflare*, or
typed as text:

```
src.as = "Cloudflare" and dst.port in (80, 443) and not src.subnet = "Guest WiFi"
```

Both forms edit the same underlying filter, so switching between them loses
nothing. Values autocomplete with friendly names. The filter language is
parsed in one place, the backend, and compiled to parameterized SQL: fields
map to fixed SQL expressions, and every value is a typed query parameter, so
filter text never becomes SQL. See [filter-language.md](filter-language.md)
for the full language and [Explore](explore.md) for the page that uses it.

## Deployment

The standard deployment is Docker Compose with three containers:

| Container | Notes |
|---|---|
| `eddymeter` | Uses host networking. This preserves exporters' real source addresses, which identify devices, and lets listener ports be changed from the UI. |
| `postgres` | Reachable only from the host. |
| `clickhouse` | Reachable only from the host. |

Default listener ports:

| Port | Use |
|---|---|
| TCP 8443 | Web UI and API over HTTPS |
| TCP 8080 | Plain HTTP, redirecting to HTTPS |
| UDP 2055 and 4739 | NetFlow and IPFIX |
| UDP 6343 | sFlow |

The web ports are unprivileged, so the container runs as a non-root user
without extra capabilities. They are set with the `EDDYMETER_HTTPS_ADDR` and
`EDDYMETER_HTTP_ADDR` environment variables (`host:port`); setting
`EDDYMETER_HTTP_ADDR` to `off` disables the redirect. They can't be changed
in the UI, so a mistake there can't lock anyone out. The flow listener ports
are changed in the UI ([Settings](settings.md#flow-collection)) and take
effect without a restart; every listener accepts NetFlow v5, v9, IPFIX, and
sFlow v5. For development, `EDDYMETER_FLOW_ADDRS`, a comma-separated list
of UDP `host:port` addresses, overrides both the NetFlow/IPFIX and the sFlow
ports.

On first run:

- database credentials are generated automatically,
- a self-signed TLS certificate is created; an admin can upload a certificate
  later,
- the web UI asks for the first admin account.

Upgrades are `docker compose pull && docker compose up -d`. Schema migrations
run automatically on startup. Eddymeter never updates itself; it only
tells admins when a new release is out (see
[Upgrading](upgrading.md)).

Host requirements: x86_64 Linux with Docker, 4 GB RAM minimum (8 GB
recommended), and disk sized for flow volume and retention. The
`internal/storage` package reads table sizes, daily partition sizes, and
free disk space from ClickHouse's `system.parts` and `system.disks`, and
projects the space the retention needs; see
[Storage](settings.md#storage).

ClickHouse's defaults assume a large, dedicated server, so `compose.yaml`
includes settings for a small host (under `configs`, so the file works on its
own):

- ClickHouse uses at most half of the host's RAM; large queries spill to
  disk or fail rather than pushing the host into swap.
- Caches and background merge threads are sized for a few GB of RAM and a
  handful of users.
- Its own server log records only warnings and errors, in a few hundred MB
  of files at most.
- The query, part, and error log tables keep 7 days; the metric, trace, and
  profiling log tables, which grow by gigabytes a month, are turned off.

## Accounts and security

- **Accounts:** local accounts with two roles. Admins can do everything;
  viewers can view, filter, and export data. There is always at least one
  admin: the last admin cannot be demoted or deleted.
- **Passwords:** hashed with argon2id (64 MiB, 3 passes, 4 lanes). The
  parameters are stored with each hash, so they can be raised later and old
  hashes are upgraded at the next sign-in. Passwords must be at least 12
  characters.
- **Sessions:** server-side. The browser holds a random token in an HttpOnly,
  Secure, SameSite=Strict cookie; PostgreSQL stores only the token's SHA-256
  hash. A session ends after 12 hours without use or 7 days after sign-in,
  and changing or resetting a password ends the user's other sessions.
- **Cross-site request forgery:** state-changing API requests from another
  origin are rejected using the browser's `Sec-Fetch-Site` and `Origin`
  headers, and request bodies must be JSON.
- **Sign-in throttling:** after repeated failures, further attempts for that
  username, or from that client address, are delayed, doubling up to 15
  minutes. Failed sign-ins take the same time whether or not the account
  exists.
- **Two-factor authentication:** optional per user, with TOTP (RFC 6238:
  HMAC-SHA-1, 6 digits, 30-second steps, one step of clock drift allowed
  either way). After a correct password, an account with two-factor gets no
  session, only a short-lived challenge (5 minutes, in an HttpOnly cookie
  limited to the sign-in endpoints) that a TOTP code or a single-use recovery
  code turns into a session. Each code is accepted once: the last used time
  step is stored, and older or equal steps are rejected. Code attempts are
  throttled per user, separately from passwords, so knowing the password
  does not allow unlimited guesses. Turning two-factor on, turning it off, and
  replacing recovery codes all ask for the password again. An admin can reset
  another user's two-factor, which signs that user out, and can require it
  for everyone; users without it are then limited to the two-factor setup
  endpoints until they enroll. See
  [Two-factor authentication](two-factor.md).
- **Account recovery:** `eddymeter admin reset-two-factor` and
  `eddymeter admin reset-password` run on the server, for when nobody can
  sign in. They connect to PostgreSQL with the service's settings, refuse to
  run against a schema that isn't fully migrated (they never migrate it
  themselves), end the user's sessions, and write an audit entry. See
  [Troubleshooting](troubleshooting.md#locked-out).
- **Secrets at rest:** TOTP keys, SNMP credentials (communities and SNMPv3
  keys), the MaxMind license key, the IPinfo and IP2Location tokens, and the
  TLS private key
  are encrypted with AES-256-GCM before they
  are stored in PostgreSQL, each bound to what it is (and to its user or
  device), with a key that Eddymeter generates on first start in
  `secret.key` in the data directory. The API never returns SNMP
  credentials or reference data keys, and stored ones are used only with the address and user they
  were saved with. Recovery codes (80 random bits each) are stored as
  SHA-256 hashes.
- **Audit log:** sign-ins, failed sign-ins, and every configuration change
  are recorded with the username and client address, and shown to admins.
  Entries keep the username after the account is deleted and never hold
  secrets. See [Audit log](audit-log.md).
- **First run:** until the first admin account exists, the web UI shows only
  the [setup wizard](setup-wizard.md), and the only account that can be
  created is that admin. The wizard's progress is stored in PostgreSQL, and
  admins are sent back to it until they finish.
- **Configuration backup:** admins can download the configuration (settings,
  users with their password hashes, devices with their interfaces and SNMP
  settings, subnet labels, saved views, and an uploaded TLS certificate) as
  one JSON file. Secrets are decrypted with `secret.key` and encrypted again,
  together with the password hashes, under a passphrase the admin chooses (Argon2id, 64 MiB, 3 passes, 4
  lanes, then AES-256-GCM), which also authenticates the rest of the file;
  `secret.key` itself is never written to a backup. A backup is restored
  only in the setup wizard of a fresh install, before any account exists,
  with the same protections as creating the first admin: the whole file is
  checked first, then written in one PostgreSQL transaction that takes the
  same lock on the users table, keeping every ID and moving the ID
  sequences past the backed-up install's, so device IDs stored with flows
  are never reused. The settings are applied to the running components
  before the transaction commits and undone if it fails. See
  [Configuration backup](backup.md).
- **TLS:** on first run Eddymeter generates a self-signed ECDSA P-256
  certificate for the host's name and addresses and stores it in PostgreSQL.
  It is valid for 397 days and is renewed automatically 30 days before it
  expires, checked at startup and every 12 hours. An admin can upload a
  certificate chain and key in [Settings](settings.md#tls-certificate)
  instead; Eddymeter checks that the key matches, the certificate is
  valid now, and the chain is in signing order, and keeps the self-signed
  certificate to revert to and to serve to clients that can't use the
  uploaded one (most browsers can't use Ed25519). The HTTPS server picks the certificate for each
  handshake from an atomically swapped value (`tls.Config.GetCertificate`),
  so an upload, a revert, or a renewal applies to new connections at once
  without a restart or dropping open ones. Admins are warned in the UI from
  30 days before an uploaded certificate expires. Eddymeter does not send
  HSTS headers, which would stop browsers from letting users accept a
  self-signed certificate.

## Technology

- **Backend:** Go
- **Databases:** PostgreSQL and ClickHouse
- **Frontend:** TypeScript, React, Vite, Tailwind, shadcn/ui, and Apache
  ECharts
  - Light and dark themes. The UI follows the operating system's setting
    until a user picks Light, Dark, or System in the user menu; the choice
    is saved in that browser. A small script file (not an inline script,
    which the Content-Security-Policy blocks) applies the saved theme before
    the page renders, so it doesn't flash light.
  - Signed-in pages use the full width of the window, so tables and charts
    grow with it; forms (Settings, Account) and long text keep a readable
    width of their own.
- **Reference data:** DB-IP Lite for AS and country by default, with optional
  MaxMind GeoLite, IPinfo Lite, or IP2Location LITE; the IANA registries for service and
  protocol names
