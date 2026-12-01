# Settings

Open **Settings** in the main navigation. Everyone who can sign in can see
the settings; only admins can change them. The page is split into
**General**, **Collection & storage**, **Network & TLS**, **Data & exports**,
and (for admins) **Backup & restore**. Each form has its own **Save**
button, and a saved change takes effect at once, without a restart.

![The Settings page: its sections, with the organization and update settings open](images/settings-light.webp#gh-light-mode-only)
![The Settings page: its sections, with the organization and update settings open](images/settings-dark.webp#gh-dark-mode-only)

Settings are stored in PostgreSQL. A setting that was never saved uses the
default listed below.

## Organization

| Setting | Default | Notes |
|---|---|---|
| Organization name | empty | Up to 100 characters. |
| Time zone | not set | An IANA time zone name, such as `America/Denver` or `Europe/Berlin`. Times in the web UI are shown in this zone for everyone. Until it is set, each person sees times in their browser's zone, and the form suggests the admin's. |

Eddymeter stores every time in UTC; the time zone only changes how times are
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

### Storage

Below the retention settings, admins see how much disk space flow data uses
and an estimate of what the retention needs:

- **Current use:** the size on disk of flow records and hourly totals, with
  their row counts, of Eddymeter's other ClickHouse tables, and of its
  PostgreSQL database.
- **Free space** on the disk ClickHouse stores flows on, as ClickHouse
  reports it. With Docker Compose this is the disk holding the
  `clickhouse-data` volume.
- **Growth per day** of flow records and of hourly totals, measured from the
  flows received. It is the median of the last 7 full days. Until a week of
  flows is stored, it uses the full days there are; until the first full
  day, it extrapolates from the flows received so far, once there is at
  least an hour of them. The card says which, and how much to trust the
  estimate. A day counts as full when it is over (in UTC) and flows arrived
  from its first hour.
- **Estimate** of the disk space flow data will need once the retention is
  reached, at the current rate. It changes as you edit the retention, before
  you save:

  ```
  flow records  = flow records per day  × (flow record days + 1)
  hourly totals = hourly totals per day × (hourly total days + 31)
  ```

  The extra day and month are there because flow records are deleted a
  whole day at a time and hourly totals a whole month at a time, so up to
  that much more than the retention stays on disk. The card compares the
  estimate, less what is already on disk, with the free space, keeping a
  reserve of 10% of the disk, and at least 5 GB, free.

On a new install the card says an estimate appears once flows arrive. The
setup wizard's collection step shows the same card.

The estimate assumes traffic stays as it is. Leave room to spare: traffic
grows, ClickHouse needs free space to merge data, and when its disk fills
up it stops storing flows.

Admins see a warning at the top of every page, with a link to this
section, when the saved retention needs more space than is free at the
current rate once the reserve is kept free, or when the ClickHouse disk
already has less than the reserve (10% of the disk, or 5 GB if that is more)
free. Shorten the retention or add disk space to clear it. Sizes are
measured at most once a minute.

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

If a saved port can't be opened when Eddymeter starts, for example
because another program took it in the meantime, Eddymeter starts anyway
with the ports that work. The Settings page and the device setup
instructions say which port is missing and why, and the setup instructions
offer only the ports that are open. Such a port doesn't block other
changes: you can still save the section, and each save, or **Try again**
next to the message, tries to open it again. Choose another port, or stop
the program that holds it. A port you add that can't be opened is still
rejected, as above.

The section also shows the ports Eddymeter is listening on now and how to
point your routers and switches at it: this server's addresses and ports,
and the settings that work well. For MikroTik routers, **Add device** on the
Devices page writes the RouterOS commands; see also
[MikroTik RouterOS](exporters/mikrotik-routeros.md). For switches that
export sFlow, see [sFlow switches](exporters/sflow.md).

The `EDDYMETER_FLOW_ADDRS` environment variable, a comma-separated list of
`host:port` addresses, overrides both lists; include an sFlow port in it if
you need one. It is meant for development
and testing. While it is set, the page says so; changes are still saved and
take effect once the variable is removed and Eddymeter restarts. A port
from the variable that can't be opened stops Eddymeter from starting.

### Web interface ports

The web interface's ports are shown but can't be changed here, because a
wrong value would lock everyone out. Set them with the
`EDDYMETER_HTTPS_ADDR` (default `:8443`) and `EDDYMETER_HTTP_ADDR`
(default `:8080`, or `off`) environment variables; with Docker Compose, use
`EDDYMETER_HTTPS_PORT` and `EDDYMETER_HTTP_PORT` in the `.env` file.

## TLS certificate

The web interface is served over HTTPS. On first run Eddymeter generates a
self-signed certificate, which browsers warn about until each user accepts
it. To avoid the warning, an admin can upload a certificate from a
certificate authority the browsers trust, such as the organization's own or
a public one.

The section shows the certificate in use: whether it is self-signed or
uploaded, its subject, the names and addresses it covers, its issuer, when
it is valid from and until, and its SHA-256 fingerprint, which users can
compare with what their browser shows.

### Upload a certificate

Paste the certificate and the private key in PEM form, or load each from a
file, and press **Upload and apply**:

- **Certificate:** the server certificate, followed by any intermediate
  certificates (the "full chain" file many certificate authorities provide).
  Certificates in another order are put in order when each one is signed by
  exactly one other; otherwise the upload is rejected. Repeated certificates
  are dropped. Up to 10 certificates and 32 KiB.
- **Private key:** RSA (2048 bits or more), ECDSA, or Ed25519, in PKCS #1
  (`BEGIN RSA PRIVATE KEY`), PKCS #8 (`BEGIN PRIVATE KEY`), or SEC 1
  (`BEGIN EC PRIVATE KEY`) form, up to 16 KiB. It must not be protected by a
  passphrase; remove one with `openssl pkey -in key.pem -out
  key-decrypted.pem`. Most browsers don't support Ed25519 certificates;
  Eddymeter serves such clients the self-signed certificate instead, so
  they aren't locked out, and warns about it.

Eddymeter rejects an upload whose key doesn't match the certificate, whose
certificate has expired or isn't valid yet, or whose certificate is only for
client authentication. If the certificate doesn't cover the address you are
using to reach Eddymeter, it is accepted with a warning, because browsers
will warn there.

The new certificate takes effect at once, without a restart: new
connections use it, and connections already open keep the old one until
they close, so reload the page to see it in your browser. The private key is
encrypted before it is stored in PostgreSQL, with the same key in
`secret.key` that protects two-factor keys (see
[Two-factor authentication](two-factor.md)). If `secret.key` is lost or
replaced, Eddymeter keeps the uploaded certificate but serves a self-signed
one, and the section says why; upload the certificate and key again, or
revert to a self-signed certificate.

### Expiry

Eddymeter doesn't renew an uploaded certificate. From 30 days before it
expires, admins see a warning at the top of every page with a link to this
section, and the warning stays after it expires. A self-signed certificate
is renewed automatically 30 days before it expires, at startup or by a check
every 12 hours.

### Revert to a self-signed certificate

**Revert to a self-signed certificate** deletes the uploaded certificate and
key. Eddymeter goes back to the self-signed certificate it used before the
upload, so browsers that accepted it still do, or generates a new one if
that one is close to expiry.

Uploads and reverts are logged at info level with the admin's username, and
recorded in the [audit log](audit-log.md).

## Reference data

| Setting | Default |
|---|---|
| AS and country source | DB-IP Lite |
| MaxMind account ID and license key | none |
| IPinfo access token | none |
| IP2Location download token | none |

AS numbers, AS names, and countries come from one of four free sources:

| Source | Needs | Updated | Eddymeter checks |
|---|---|---|---|
| DB-IP Lite | nothing | monthly | every six hours from the start of each month until the new release is out |
| MaxMind GeoLite | a free [MaxMind account](https://www.maxmind.com/en/geolite2/signup): its account ID and a license key | twice a week | daily, with a request that doesn't count against MaxMind's daily download limit |
| IPinfo Lite | a free [IPinfo account](https://ipinfo.io/signup): its access token | daily | weekly, because checking means downloading the whole file (about 25 MB) |
| IP2Location LITE | a free [IP2Location LITE account](https://www.ip2location.com/register?id=lite): its download token | on the 1st and 15th | once per release, a day after it comes out, because checking means downloading both files (about 7 and 6 MB) and IP2Location asks for few downloads |

MaxMind downloads come from `download.maxmind.com`, which redirects to a
Cloudflare R2 storage host; a firewall or proxy must allow both. IPinfo
downloads come from `ipinfo.io`. IP2Location downloads come from
`www.ip2location.com`, which also redirects to a Cloudflare R2 storage
host.

The license key and the tokens are encrypted before they are stored in
PostgreSQL, with the same key in `secret.key` that protects two-factor keys.
If `secret.key` is lost or replaced, they can't be decrypted and must be
entered again. The API never returns them: the settings say only whether
each is set. Leave a field blank to keep the saved value. Saving another
source deletes the saved credentials of the previous one; that is also how
to remove them.

**Test credentials** asks the chosen source whether it accepts the
credentials in the form (or the saved ones, for blank fields) without saving
them or downloading data. For MaxMind it checks the release date of the
GeoLite ASN database; for IPinfo it asks for the first byte of the database.
IP2Location counts every request as a download, so it has no test: its
token is checked when the data downloads after you save, and the dataset
status shows **Key rejected** if IP2Location refuses it.

When you save a different source, Eddymeter downloads its data at once in
the background. The data in use stays in use until all of the new source's
data has downloaded and checked out; then it is replaced, AS names update in
reports, and the old source's files are deleted. If the download fails, for
example because a key is wrong, the old data stays in use and the dataset
status shows **Key rejected** or **Update failed** with the reason. A
rejected key is tried again after six hours, or at once when you save new
credentials or press **Check for updates now**.

IP2Location LITE is downloaded at most once per release, and a failed
download is tried again after six hours at the soonest, even when no data
is loaded yet. **Check for updates now** skips its files while the newest
release is in use or was already checked.

Each source requires an attribution wherever its data is shown, so the
footer of every page shows the one for the data in use:

| Source | License | Attribution |
|---|---|---|
| DB-IP Lite | [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) | "IP Geolocation by DB-IP", linking to db-ip.com |
| MaxMind GeoLite | [GeoLite End User License Agreement](https://www.maxmind.com/en/geolite2/eula) | "This product includes GeoLite Data created by MaxMind, available from https://www.maxmind.com." |
| IPinfo Lite | [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) | "IP address data powered by IPinfo", linking to ipinfo.io |
| IP2Location LITE | [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) | "Eddymeter uses the IP2Location LITE database for IP geolocation." and "Eddymeter uses the IP2Location ASN LITE database for autonomous system lookup.", each linking to ip2location.com |

Each install downloads the data with its own account; Eddymeter doesn't
ship or redistribute any of it.

The section lists each dataset (AS numbers, countries, and service and
protocol names) with its source, version, status, and when it was last
updated and checked. Eddymeter checks for new data on its own; admins can
press **Check for updates now** to check at once, for example after fixing
the server's internet access. See [Architecture](architecture.md#reference-data)
for how updates work offline.

## Export

| Setting | Default | Range |
|---|---|---|
| Raw export row limit | 1,000,000 rows | 1 to 100,000,000 |

Raw CSV exports contain individual flow records, oldest first. An export
stops at this many rows. The Explore page shows the limit in its **Export**
menu and says when an export was cut short; the API reports it in the
`X-Eddymeter-Capped` trailer (see [Explore](explore.md#export)). A larger
limit makes bigger files and longer-running queries; ClickHouse sorts the
records by time, spilling to disk when the sort needs more memory than its
limit.

## Audit log

| Setting | Default | Range |
|---|---|---|
| Keep audit log entries for | 365 days | 1 to 3,650 days |

Only admins see this section. The [audit log](audit-log.md) records
sign-ins and configuration changes, including changes to these settings.
Entries older than this are deleted when Eddymeter starts and then every
hour, so a shorter period takes effect within an hour.

## Updates

| Setting | Default |
|---|---|
| Check for updates | on |

Only admins see this section. While it is on, the server asks GitHub's
public API for the latest Eddymeter release shortly after it starts and
then about once a day. The request names only the Eddymeter version, in
its `User-Agent`. When a newer release is out, admins see a notice at the
top of every page with the new version, a link to its release notes, and
the upgrade command; viewers see nothing. **Dismiss** hides the notice in
that browser until the next release.

Turn it off to make no requests at all. Without internet access the check
fails quietly: the server logs it once, and the UI shows no error.
Development builds, whose version isn't a release number, are never
checked. Eddymeter never updates itself; see
[Upgrading](upgrading.md).

## Backup

Only admins see this section. **Download backup** saves the whole
configuration in one file, with its secrets encrypted with a passphrase you
choose; restore it in the setup wizard of a new install. See
[Configuration backup](backup.md).

## API

The settings page uses these endpoints:

| Request | Who | Does |
|---|---|---|
| `GET /api/settings` | anyone signed in | Every setting, its limits, and server details such as the ports in use |
| `PUT /api/settings/organization` | admins | `{"name": "Example Co", "time_zone": "America/Denver"}` |
| `PUT /api/settings/retention` | admins | `{"flow_days": 30, "hourly_days": 365}`; without `hourly_days`, the hourly retention is kept |
| `PUT /api/settings/collection` | admins | `{"listen_addrs": ["2055", "192.0.2.1:4739"], "sflow_listen_addrs": ["6343"]}`; without `sflow_listen_addrs`, the sFlow ports are kept. Every successful save, even an unchanged one, retries ports that could not be opened |
| `PUT /api/settings/reference-data` | admins | `{"geo_source": "maxmind-geolite", "maxmind_account_id": "123456", "maxmind_license_key": "…", "ipinfo_token": "…", "ip2location_token": "…"}`; `geo_source` is `dbip-lite`, `maxmind-geolite`, `ipinfo-lite`, or `ip2location-lite`. An empty or missing account ID, key, or token of the chosen source keeps the saved one; the other sources' credentials are deleted. Responses never include the key or tokens, only `maxmind_license_key_set`, `ipinfo_token_set`, and `ip2location_token_set` |
| `POST /api/settings/reference-data/test` | admins | The same body; checks the credentials without saving them. Returns `{"ok": true}`, or `{"ok": false, "rejected": true, "message": "…"}`, where `rejected` means the source refused them rather than couldn't be reached. For IP2Location it checks only that a token is set, since every request to IP2Location counts as a download |
| `PUT /api/settings/export` | admins | `{"raw_row_cap": 1000000}` |
| `PUT /api/settings/updates` | admins | `{"check": true}`; without `check`, the setting is kept |
| `PUT /api/settings/audit` | admins | `{"retention_days": 365}` |
| `GET /api/updates` | admins | The running version and the latest release: `{"enabled": true, "current_version": "1.2.3", "development_build": false, "update_available": true, "latest_release": {"version": "1.3.0", "tag": "v1.3.0", "url": "https://github.com/…", "published_at": "…"}, "checked_at": "…"}` |
| `GET /api/storage` | admins | Disk use, growth per day, free space, and the estimate for the saved retention (see below) |
| `GET /api/reference-data` | anyone signed in | Each dataset's source, version, and status, and the configured AS and country source (`geoSource`); error messages are for admins only |
| `POST /api/reference-data/check` | admins | Check for reference data updates now |
| `GET /api/tls-certificate` | anyone signed in | The certificate in use, warnings, and upload limits |
| `PUT /api/tls-certificate` | admins | `{"certificate": "-----BEGIN CERTIFICATE-----…", "private_key": "-----BEGIN PRIVATE KEY-----…"}` |
| `POST /api/tls-certificate/self-signed` | admins | Revert to a self-signed certificate |

Each `PUT` replaces one section and returns the same body as `GET`, and a
change is recorded in the [audit log](audit-log.md). Invalid
input gets HTTP 400 with a message for each field:

```json
{"error": "Port 2055 is listed more than once.", "fields": {"listen_addrs": "Port 2055 is listed more than once."}}
```

The TLS certificate endpoints each return the certificate in use afterward,
in the same form as `GET /api/tls-certificate`:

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

`GET /api/storage` returns sizes in bytes. `disk` and `postgres_bytes` are
`null` when they can't be read, `projection` is `null` until the growth
is known (`growth.method` is then `none`), and `days` lists the last days
with flows, oldest first:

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

`growth.method` is `median`, `latest_day`, `partial_day`, or `none`;
`growth.confidence` is `high` (a week of full days), `medium` (2 to 6),
`low` (one full day, or a partial-day extrapolation), or `none`.
`warnings` may hold `projection_exceeds_free` (`projection.additional_bytes`
doesn't fit in the free space less the reserve) and `low_free_space` (less
than the reserve is free). If
ClickHouse can't be reached, the request gets HTTP 503.

`certificate.problem` explains why an uploaded certificate isn't being
served, when it isn't. An upload that can't be used gets HTTP 400 in the
form above, with the message under `certificate` or `private_key`.
