# Architecture

> **Status:** Flowalyzer is in early development. This document describes the
> intended design; parts of it are not implemented yet and may change.

Flowalyzer collects flow data (NetFlow v5/v9, IPFIX, and sFlow) from routers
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
  report the same traffic more than once; Flowalyzer accounts for this by
  design rather than leaving it to the user.

## Components

```
  Routers / switches                       Browser
  (NetFlow v5/v9, IPFIX, sFlow)               │ HTTPS
          │ UDP                               │
          ▼                                   ▼
 ┌──────────────────────── flowalyzer (Go, one binary) ─────────────────────┐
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

Flowalyzer is a single Go binary with the web UI embedded. It contains these
components:

- **Collector:** UDP listeners. The protocol version is detected per packet,
  so a single port accepts NetFlow v5, v9, and IPFIX.
- **Decoder:** decodes flow packets, using the GoFlow2 library, and caches v9
  and IPFIX templates per exporter.
- **Device gate:** exporters are identified by source IP.
  - A new exporter appears in the UI as *pending*, and its flows are discarded
    until an admin approves it.
  - This keeps setup simple without accepting data from anything on the
    network.
- **Enricher:** adds facts that are true at the time of the flow: AS number
  and country for each address, and scaling by sampling rate.
- **Batch writer:** bulk-inserts flows into ClickHouse, with backpressure so
  memory use stays bounded if the database falls behind.
- **SNMP poller (optional):** reads interface names, descriptions, and speeds
  from devices. SNMP is never required; names can be entered by hand.
- **Reference data updater:** downloads AS and country databases and the IANA
  service-name and protocol registries when internet access is available.
- **Query engine:** turns filters into parameterized ClickHouse SQL and picks
  raw or rolled-up data depending on the time range.
- **API and UI:** a JSON API with session authentication, and a React
  single-page app.

## Storage

Flowalyzer uses two databases, each for the kind of data it handles best.

| | PostgreSQL | ClickHouse |
|---|---|---|
| Holds | Users, settings, devices, interfaces, subnet labels, saved views | Flow records and hourly rollups |
| Size | Small | Billions of rows |
| Pattern | Reads and edits with transactions | Continuous inserts, large aggregations |

ClickHouse is a columnar database. Its compression keeps flow data roughly an
order of magnitude smaller than in a row-oriented database. It can filter and
aggregate billions of rows in about a second, which is what makes ad-hoc
filtering feel instant.

Flowalyzer fully manages its ClickHouse schema, migrations, retention, and
rollups. Users never need to write ClickHouse SQL.

Retention is set in the UI. The defaults are 30 days of individual flow
records and 1 year of hourly rollups; ClickHouse removes expired data
automatically.

## Names are resolved at query time

Flow records store identifiers: device ID, interface index, addresses, AS
number, and country code. Friendly names are looked up when a report runs,
from small name tables that Flowalyzer keeps in sync between PostgreSQL and
ClickHouse.

As a result, naming things later applies to historical data. If you label
`10.0.20.0/24` as "Accounting" today, last month's reports say "Accounting"
too.

AS number and country are stored with each flow because they record a
historical fact: who held an address at the time. AS names are looked up at
query time like everything else.

## Counting each conversation once

A router that exports flows on several interfaces can report one conversation
several times. A download, for example, is seen arriving on the WAN interface
and leaving on a LAN interface. Summing those records double-counts traffic.
With NAT, WAN-side records also hide which internal host was involved.

Flowalyzer handles this with **interface roles**:

1. **Assigning roles.** Each interface is marked `wan`, `lan`, or `ignore`.
   Flowalyzer suggests roles from interface names, and an admin confirms them.
2. **Deriving direction.** From each record's input and output interface
   roles, Flowalyzer derives a direction: **Outbound** (LAN → WAN),
   **Inbound** (WAN → LAN), **Internal** (LAN → LAN), or **Router** (traffic
   to or from the device itself).
3. **Counting once.** By default, reports count each conversation once, using
   the records that carry internal addresses. An "all records" mode shows
   everything, for troubleshooting.

Roles are applied at query time, so correcting a role corrects historical
reports.

## Filtering

Filters can be built visually, as chips such as *Source AS is Cloudflare*, or
typed as text:

```
src.as = "Cloudflare" and dst.port in (80, 443) and not src.subnet = "Guest WiFi"
```

Both forms edit the same underlying filter, so switching between them loses
nothing. Values autocomplete with friendly names. The filter language is
parsed in one place, the backend, and compiled to parameterized SQL.

## Deployment

The standard deployment is Docker Compose with three containers:

| Container | Notes |
|---|---|
| `flowalyzer` | Uses host networking. This preserves exporters' real source addresses, which identify devices, and lets listener ports be changed from the UI. |
| `postgres` | Reachable only from the host. |
| `clickhouse` | Reachable only from the host. |

Default listener ports (changeable in the UI):

| Port | Use |
|---|---|
| TCP 8443 | Web UI over HTTPS |
| TCP 8080 | Plain HTTP, redirecting to HTTPS |
| UDP 2055 and 4739 | NetFlow and IPFIX |
| UDP 6343 | sFlow |

On first run:

- database credentials are generated automatically,
- a self-signed TLS certificate is created; an admin can upload a certificate
  later.

Upgrades are `docker compose pull && docker compose up -d`. Schema migrations
run automatically on startup.

Host requirements: x86_64 Linux with Docker, 4 GB RAM minimum (8 GB
recommended), and disk sized for flow volume and retention.

## Technology

- **Backend:** Go
- **Databases:** PostgreSQL and ClickHouse
- **Frontend:** TypeScript, React, Vite, Tailwind, shadcn/ui, and Apache
  ECharts
- **Reference data:** DB-IP Lite for AS and country by default, with optional
  MaxMind GeoLite2 or IPinfo; the IANA registries for service and protocol
  names
