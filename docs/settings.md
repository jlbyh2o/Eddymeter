# Settings

Open **Settings** in the main navigation. Everyone who can sign in can see
the settings; only admins can change them. Each section has its own **Save**
button, and a saved change takes effect at once, without a restart.

Settings are stored in PostgreSQL. A setting that was never saved uses the
default listed below.

## Organization

| Setting | Default | Notes |
|---|---|---|
| Organization name | empty | Up to 100 characters. |
| Time zone | not set | An IANA time zone name, such as `America/Denver` or `Europe/Berlin`. Times in the web UI are shown in this zone for everyone. Until it is set, each person sees times in their browser's zone, and the form suggests the admin's. |

Flowalyzer stores every time in UTC; the time zone only changes how times are
shown.

## Data retention

| Setting | Default | Range |
|---|---|---|
| Keep flow records for | 30 days | 1 to 365 days |
| Keep hourly totals for | 365 days | 7 to 3,650 days, and at least as long as flow records |

Flow records older than this are deleted automatically, a whole day at a
time. Shortening the period deletes the older records in the background,
usually within a day. Longer retention needs more disk space.

Individual flow records are kept for at most a year: ClickHouse stores them
in one partition per day and slows down with many more partitions than that.

Hourly totals sum traffic per hour without client ports and a few other
details, so they take far less space than flow records and keep long
history; reports over long or old time ranges read them (see
[Explore](explore.md#resolution)). They are stored one partition per month
and deleted a whole month at a time, once the month's last hour is past the
retention period.

## Flow collection

| Setting | Default |
|---|---|
| NetFlow and IPFIX ports | UDP `2055` and `4739` |
| sFlow ports | UDP `6343` |

Each entry is a UDP port, which listens on every address of the server, or
an `address:port` pair, such as `192.0.2.1:2055` or `[2001:db8::1]:4739`,
which listens on one address only. Up to 16 entries in each list. Every port
accepts NetFlow v5, NetFlow v9, IPFIX, and sFlow v5, whichever list it is
in; 2055 is the usual NetFlow port, 4739 the standard IPFIX port, and 6343
the standard sFlow port. The two lists exist so each protocol gets its
usual port and the setup instructions can name the right one. The sFlow
list may be empty, which closes the sFlow port; a port can't be in both
lists.

A change takes effect immediately. Ports that stay in the list keep
receiving without interruption. If a new port can't be opened, for example
because another program uses it or it is below 1024, nothing changes: the
old ports keep working and the page says why.

If a saved port can't be opened when Flowalyzer starts, for example
because another program took it in the meantime, Flowalyzer starts anyway
with the ports that work, and the Settings page says which port is missing
and why, so you can choose another one.

The section also shows the ports Flowalyzer is listening on now and how to
point your routers and switches at it: this server's addresses and ports,
and the settings that work well. For MikroTik routers, **Add device** on the
Devices page writes the RouterOS commands; see also
[MikroTik RouterOS](exporters/mikrotik-routeros.md). For switches that
export sFlow, see [sFlow switches](exporters/sflow.md).

The `FLOWALYZER_FLOW_ADDRS` environment variable, a comma-separated list of
`host:port` addresses, overrides both lists; include an sFlow port in it if
you need one. It is meant for development
and testing. While it is set, the page says so; changes are still saved and
take effect once the variable is removed and Flowalyzer restarts. A port
from the variable that can't be opened stops Flowalyzer from starting.

### Web interface ports

The web interface's ports are shown but can't be changed here, because a
wrong value would lock everyone out. Set them with the
`FLOWALYZER_HTTPS_ADDR` (default `:8443`) and `FLOWALYZER_HTTP_ADDR`
(default `:8080`, or `off`) environment variables; with Docker Compose, use
`FLOWALYZER_HTTPS_PORT` and `FLOWALYZER_HTTP_PORT` in the `.env` file.

## Reference data

| Setting | Default |
|---|---|
| AS and country source | DB-IP Lite |

DB-IP Lite is free, needs no account, and is updated monthly. It is the only
source for now; other sources may be added later.

The section lists each dataset (AS numbers, countries, and service and
protocol names) with its version, status, and when it was last updated and
checked. Flowalyzer checks for new data on its own; admins can press
**Check for updates now** to check at once, for example after fixing the
server's internet access. See [Architecture](architecture.md#reference-data)
for how updates work offline.

## Export

| Setting | Default | Range |
|---|---|---|
| Raw export row limit | 1,000,000 rows | 1 to 100,000,000 |

Raw CSV exports contain individual flow records, oldest first. An export
stops at this many rows. The Explore page shows the limit in its **Export**
menu and says when an export was cut short; the API reports it in the
`X-Flowalyzer-Capped` trailer (see [Explore](explore.md#export)). A larger
limit makes bigger files and longer-running queries; ClickHouse sorts the
records by time, spilling to disk when the sort needs more memory than its
limit.

## API

The settings page uses these endpoints:

| Request | Who | Does |
|---|---|---|
| `GET /api/settings` | anyone signed in | Every setting, its limits, and server details such as the ports in use |
| `PUT /api/settings/organization` | admins | `{"name": "Example Co", "time_zone": "America/Denver"}` |
| `PUT /api/settings/retention` | admins | `{"flow_days": 30, "hourly_days": 365}`; without `hourly_days`, the hourly retention is kept |
| `PUT /api/settings/collection` | admins | `{"listen_addrs": ["2055", "192.0.2.1:4739"], "sflow_listen_addrs": ["6343"]}`; without `sflow_listen_addrs`, the sFlow ports are kept |
| `PUT /api/settings/reference-data` | admins | `{"geo_source": "dbip-lite"}` |
| `PUT /api/settings/export` | admins | `{"raw_row_cap": 1000000}` |
| `POST /api/reference-data/check` | admins | Check for reference data updates now |

Each `PUT` replaces one section and returns the same body as `GET`. Invalid
input gets HTTP 400 with a message for each field:

```json
{"error": "Port 2055 is listed more than once.", "fields": {"listen_addrs": "Port 2055 is listed more than once."}}
```
