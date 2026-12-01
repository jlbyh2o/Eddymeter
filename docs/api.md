# HTTP API

Eddymeter's web interface talks to the backend over a JSON HTTP API under
`/api/`. You do not need the API for everyday use, but scripts and automation
can call these endpoints using a signed-in session cookie.

Unless noted otherwise, read endpoints allow any signed-in user (Admin or
Viewer) and write endpoints require an **Admin** account. Invalid requests
return HTTP `400` with an `error` message (and a `fields` map for form
validation errors).

## Setup and backup

| Method and path | Who | Purpose |
|---|---|---|
| `GET /api/setup/system-check` | Anyone until first admin exists, then admins | Check PostgreSQL, ClickHouse, memory, and free disk space |
| `POST /api/backup` | Admins | `{"passphrase": "…"}`; downloads an encrypted configuration backup file |
| `POST /api/setup/restore/check` | Anyone until first admin exists | `{"backup": "<file contents>", "passphrase": "…"}`; validates a backup and returns `{"summary": {…}}` |
| `POST /api/setup/restore` | Anyone until first admin exists | Same body; validates and restores the backup, returning its summary |

Once the first admin account exists, the restore endpoints return `409`.
Backup, check, and restore requests run one at a time; concurrent calls return
`409`.

## Devices and health

| Method and path | Who | Purpose |
|---|---|---|
| `GET /api/devices` | Signed-in | List devices, including a `health` summary (`status` and `reasons`) for each approved device |
| `GET /api/devices/{id}/health` | Signed-in | Full health report: live counters, 24-hour `flow_rate` history, sampling rates, and counting hints (`kind`, `severity`, `title`, `detail`) |
| `POST /api/devices/{id}/dismissed-prefixes` | Admins | Stop suggesting a prefix as an internal network for the device: `{"prefix": "2001:db8:1:2::/64"}`. A `public_lan_prefixes` hint lists its suggestions in `prefixes` (`prefix`, `bytes`, `share` from 0 to 1, and a default `label_name`), and health reports list dismissed ones in `dismissed_prefixes`. To add a suggestion, create a subnet label with `"internal": true` |
| `DELETE /api/devices/{id}/dismissed-prefixes/{prefix}` | Admins | Suggest a dismissed prefix again (escape the `/` in the path or not, either works) |
| `PUT /api/devices/{id}/direction` | Admins | Set how the device's traffic direction is derived: `{"direction_from": "interfaces"}` (interface roles, the default) or `"addresses"`. Devices include `direction_from` |

## Explore, filters, exports, and saved views

| Method and path | Purpose |
|---|---|
| `GET /api/filter/fields` | Field catalog (including whether each field works on hourly rollups) |
| `POST /api/filter/parse` | `{"text": "…"}`; parses filter text into JSON AST, canonical text, chips, and diagnostics |
| `POST /api/filter/render` | `{"ast": {…}}`; renders canonical text and chips from a filter AST |
| `GET /api/filter/values?field=&op=&q=` | Autocomplete value suggestions for a field |
| `POST /api/filter/complete` | `{"text": "…", "cursor": 0}`; text-mode completions at a cursor position |
| `POST /api/explore/query` | Run a report |
| `GET /api/export/summary` | Download the report summary table as CSV |
| `GET /api/export/flows` | Download matching raw flow records as CSV |
| `GET /api/saved-views` | List your personal views and all shared views |
| `POST /api/saved-views` | `{"name", "shared", "state"}`; create a saved view |
| `GET /api/saved-views/{id}` | Fetch one saved view |
| `PATCH /api/saved-views/{id}` | `{"name", "shared", "state"}`; update omitted-safe fields |
| `DELETE /api/saved-views/{id}` | Delete a saved view |

### Report queries

`POST /api/explore/query` accepts a time range (`range`, such as `"1h"`, or
RFC 3339 `from` and `to`), a filter (`ast` or `filter` text), `group_by`,
`metric` (`bps`, `bytes`, `packets`, or `flows`), `limit`, and
`include_ignored`. Responses include bucket timestamps, top groups with friendly
names and ready-made filter text, `Other`, totals, notices, and `resolution`
(`raw` or `hourly`). Filters are compiled to SQL on the server only.

### CSV exports

`GET /api/export/summary` and `GET /api/export/flows` accept the same report
settings as URL query parameters (`range` or `from`/`to`, `filter`, `group_by`,
`metric`, `limit`, `include_ignored`; raw exports ignore grouping, metric, and
limit).

- The filename is returned in `Content-Disposition`.
- `GET /api/export/flows` sends the configured row limit in
  `X-Eddymeter-Row-Cap` and streams the CSV with HTTP trailers
  `X-Eddymeter-Rows` and `X-Eddymeter-Capped` (`true` if more records matched).
- A `HEAD` request validates parameters and authentication without running the
  export.

### Saved views

A saved view's `state` is a JSON object (up to 16 KB) with `version` (`1`) and
`search` holding the Explore URL parameters, for example
`{"version": 1, "search": {"f": "service = https", "r": "7d", "n": 20}}`. Each
returned view includes `owner_id` (`null` if the owner was deleted),
`owner_name`, `mine`, and `can_edit`. Editing a view you cannot change returns
`403`; accessing one you cannot see returns `404`.

## Subnet labels

| Method and path | Who | Purpose |
|---|---|---|
| `GET /api/subnet-labels` | Signed-in | List labels with their CIDR networks |
| `POST /api/subnet-labels` | Admins | Create a label: `{"name", "description", "internal", "cidrs": [...]}` (`internal` defaults to `true`) |
| `GET /api/subnet-labels/{id}` | Signed-in | Get one label |
| `PATCH /api/subnet-labels/{id}` | Admins | Update `name`, `description`, `internal`, or `cidrs` (replaces all networks) |
| `DELETE /api/subnet-labels/{id}` | Admins | Delete a label |
| `POST /api/subnet-labels/{id}/cidrs` | Admins | Add one CIDR: `{"cidr": "10.0.21.0/24"}` |
| `DELETE /api/subnet-labels/{id}/cidrs/{cidr}` | Admins | Remove one CIDR |
| `GET /api/subnet-lookup?address=10.0.20.15` | Signed-in | List labeled networks containing an address, most specific first |

Duplicate names or CIDRs return `409`; unknown labels return `404`.

## Settings, storage, and TLS

| Method and path | Who | Purpose |
|---|---|---|
| `GET /api/settings` | Signed-in | All settings, limits, and active server ports |
| `PUT /api/settings/organization` | Admins | `{"name": "Example Co", "time_zone": "America/Denver"}` |
| `PUT /api/settings/retention` | Admins | `{"flow_days": 30, "hourly_days": 365}` |
| `PUT /api/settings/collection` | Admins | `{"listen_addrs": ["2055", "4739"], "sflow_listen_addrs": ["6343"]}` (retries failed ports on save) |
| `PUT /api/settings/reference-data` | Admins | Set `geo_source` (`dbip-lite`, `maxmind-geolite`, `ipinfo-lite`, or `ip2location-lite`) and optional credentials; blank fields keep existing secrets |
| `POST /api/settings/reference-data/test` | Admins | Test reference-data credentials without saving |
| `PUT /api/settings/export` | Admins | `{"raw_row_cap": 1000000}` |
| `PUT /api/settings/updates` | Admins | `{"check": true}` |
| `PUT /api/settings/audit` | Admins | `{"retention_days": 365}` |
| `GET /api/updates` | Admins | Running version and latest GitHub release info |
| `GET /api/storage` | Admins | ClickHouse and PostgreSQL disk usage, daily growth, and retention projection (`503` if ClickHouse is unreachable) |
| `GET /api/reference-data` | Signed-in | Dataset versions and status (error messages shown to admins only) |
| `POST /api/reference-data/check` | Admins | Trigger an immediate reference-data update check |
| `GET /api/tls-certificate` | Signed-in | Active certificate metadata, warnings, and upload limits |
| `PUT /api/tls-certificate` | Admins | `{"certificate": "-----BEGIN CERTIFICATE-----…", "private_key": "-----BEGIN PRIVATE KEY-----…"}` |
| `POST /api/tls-certificate/self-signed` | Admins | Revert to the self-signed certificate |

Each `PUT /api/settings/*` endpoint returns the updated settings object (matching
`GET /api/settings`) and records an entry in the [audit log](audit-log.md).

<details>
<summary>Example <code>GET /api/storage</code> and <code>GET /api/tls-certificate</code> responses</summary>

`GET /api/storage` (sizes in bytes; `growth.method` is `median`, `latest_day`, `partial_day`, or `none`; `warnings` may include `projection_exceeds_free` and `low_free_space`):

```json
{
  "measured_at": "2026-11-30T12:00:00Z",
  "flows": {"bytes": 7000000000, "rows": 70000000},
  "hourly": {"bytes": 1000000000, "rows": 1000000},
  "other_clickhouse_bytes": 2000000,
  "postgres_bytes": 12000000,
  "disk": {"path": "/var/lib/clickhouse/", "free_bytes": 200000000000, "total_bytes": 500000000000},
  "days": [{"date": "2026-11-29", "flow_bytes": 1000000000, "hourly_bytes": 100000000, "complete": true}],
  "growth": {
    "flow_bytes_per_day": 1000000000, "hourly_bytes_per_day": 100000000,
    "method": "median", "complete_days": 7, "sample_hours": 0, "confidence": "high"
  },
  "retention": {"flow_days": 30, "hourly_days": 365},
  "projection": {
    "flow_days": 30, "hourly_days": 365, "flow_bytes": 31000000000, "hourly_bytes": 39600000000,
    "total_bytes": 70600000000, "additional_bytes": 62600000000
  },
  "warnings": []
}
```

`GET /api/tls-certificate`:

```json
{
  "certificate": {
    "subject": "CN=flows.example.com", "issuer": "CN=Example CA",
    "dns_names": ["flows.example.com"], "ip_addresses": [],
    "not_before": "2026-01-01T00:00:00Z", "not_after": "2027-01-01T00:00:00Z",
    "fingerprint_sha256": "3A:1F:…", "chain_length": 2,
    "self_signed": false, "expires_soon": false, "expired": false
  },
  "warnings": [],
  "limits": {"max_certificate_bytes": 32768, "max_private_key_bytes": 16384}
}
```

</details>

## Audit log

| Method and path | Who | Purpose |
|---|---|---|
| `GET /api/audit-log` | Admins | Paginated audit entries, newest first |

Optional query parameters: `actor` (exact username, case-insensitive),
`action` (action prefix such as `device.` or `auth.login`), `since` / `until`
(RFC 3339; `until` is exclusive), `limit` (default `50`, max `500`), and
`cursor` (`next_cursor` from the previous page).

```json
{
  "entries": [
    {
      "id": 42, "time": "2026-11-30T17:04:05.123456Z",
      "actor_id": 1, "actor_name": "admin", "client_addr": "192.0.2.10",
      "action": "device.approve", "target_type": "device", "target_id": "3",
      "summary": "Approved device 192.0.2.1 as \"Edge router\""
    }
  ],
  "next_cursor": "1796058245123456_41"
}
```
