# Settings

Open **Settings** in the sidebar. Anyone signed in can view settings; only
admins can change them. Each section has its own **Save** button and takes
effect immediately without restarting Eddymeter.

![The Settings page: its sections, with the organization and update settings open](images/settings-light.webp#gh-light-mode-only)
![The Settings page: its sections, with the organization and update settings open](images/settings-dark.webp#gh-dark-mode-only)

## Organization

| Setting | Default | Notes |
|---|---|---|
| **Organization name** | empty | Displayed in the sidebar (up to 100 characters) |
| **Time zone** | browser default | IANA name (e.g., `America/Denver`, `Europe/Berlin`); controls how timestamps display for everyone (stored in UTC) |

## Data retention

| Setting | Default | Range |
|---|---|---|
| **Keep flow records for** | 30 days | 1 to 365 days |
| **Keep hourly totals for** | 365 days | 7 to 3,650 days (at least as long as flow records) |

Flow records are pruned automatically a day at a time, and hourly totals a
month at a time (see [Explore resolution](explore.md#resolution)).

### Storage

Below retention, admins see current disk use (ClickHouse flow tables and
PostgreSQL), free space on the ClickHouse volume, measured daily growth, and
an interactive estimate of how much space your retention settings will need
once full.

Eddymeter displays a top-of-page warning for admins if the projected retention
exceeds available free space (keeping a 10% / 5 GB safety reserve) or if free
space drops below that reserve.

<details>
<summary>How the storage estimate is calculated</summary>

Daily growth uses the median of the last 7 complete UTC days (or extrapolates
from available hours on a fresh install). The projection adds one extra day
for flow records and 31 days for hourly totals to account for whole-day and
whole-month partition drops:

```
flow records  = flow bytes per day  × (flow days + 1)
hourly totals = hourly bytes per day × (hourly days + 31)
```

Leave extra headroom for traffic growth and ClickHouse background merges.

</details>

## Flow collection

| Setting | Default |
|---|---|
| **NetFlow and IPFIX ports** | UDP `2055`, `4739` |
| **sFlow ports** | UDP `6343` |

Enter a port (`2055`) to listen on all interfaces or `address:port`
(`192.0.2.1:2055`) to bind one address. Every open port auto-detects NetFlow
v5/v9, IPFIX, and sFlow v5; the two lists simply keep defaults and setup
instructions organized.

Changes apply immediately without dropping active ports. If a saved port is
busy at startup, Eddymeter starts with the remaining ports and shows a
**Try again** button in Settings.

> **Web UI ports** (`8443` HTTPS, `8080` HTTP redirect) are configured via
> `.env` (`EDDYMETER_HTTPS_PORT` and `EDDYMETER_HTTP_PORT`) rather than the
> web UI so a typo can't lock you out. See [Installation](installation.md#ports).

## TLS certificate

Eddymeter generates a self-signed HTTPS certificate on first start (renewed
automatically 30 days before expiry). To remove browser warnings, an admin can
upload a trusted certificate under **Network & TLS**:

1. Paste or load your **Certificate** (server cert + any intermediate chain in
   PEM format) and unencrypted **Private key** (RSA 2048+, ECDSA, or Ed25519
   in PEM format).
2. Click **Upload and apply**—new connections use it right away (reload the
   page to confirm).

Uploaded certificates are not auto-renewed; admins see a warning banner
starting 30 days before expiry. Use **Revert to a self-signed certificate** at
any time to remove an uploaded certificate.

<details>
<summary>Certificate format and encryption notes</summary>

- If your private key is passphrase-protected, decrypt it first with
  `openssl pkey -in key.pem -out key-decrypted.pem`.
- Most browsers don't support Ed25519 TLS certificates; Eddymeter warns and
  falls back to the self-signed certificate for incompatible clients.
- Private keys are encrypted in PostgreSQL using `secret.key` (stored in the
  `eddymeter-data` volume).

</details>

## Reference data

Eddymeter downloads free AS and country databases automatically and keeps them
up to date:

| Source | Account required? | Update cadence |
|---|---|---|
| **DB-IP Lite** *(default)* | No | Monthly |
| **MaxMind GeoLite** | Free [MaxMind account](https://www.maxmind.com/en/geolite2/signup) (account ID + license key) | Checked daily |
| **IPinfo Lite** | Free [IPinfo account](https://ipinfo.io/signup) (access token) | Checked weekly |
| **IP2Location LITE** | Free [IP2Location LITE account](https://www.ip2location.com/register?id=lite) (download token) | Twice monthly |

Use **Test credentials** before saving (MaxMind and IPinfo), or **Check for
updates now** to force a refresh. Switching sources downloads the new data in
the background and swaps it in only once verified. Without internet access,
everything else keeps working (AS and country show as unknown; see
[Architecture](architecture.md#reference-data)).

<details>
<summary>Firewall domains, credentials, and required attributions</summary>

- **Outbound hosts:** MaxMind downloads from `download.maxmind.com` (redirects
  to Cloudflare R2); IPinfo from `ipinfo.io`; IP2Location from
  `www.ip2location.com` (redirects to Cloudflare R2).
- **Credentials:** License keys and tokens are encrypted with `secret.key` in
  PostgreSQL and never sent back to the browser. Switching sources deletes the
  previous source's credentials.
- **Attribution:** Eddymeter automatically displays the active source's
  required attribution in the page footer (DB-IP Lite CC BY 4.0, MaxMind
  GeoLite EULA, IPinfo Lite CC BY-SA 4.0, or IP2Location LITE CC BY-SA 4.0).

</details>

## Export

| Setting | Default | Range |
|---|---|---|
| **Raw export row limit** | `1,000,000` rows | `1` to `100,000,000` |

Caps how many individual flow records a single raw CSV download returns (see
[Explore exports](explore.md#export)). Larger limits create bigger files and
longer queries.

## Audit log

| Setting | Default | Range |
|---|---|---|
| **Keep audit log entries for** | 365 days | 1 to 3,650 days |

Admins only. Older entries are pruned on startup and hourly afterward. See
[Audit log](audit-log.md).

## Updates

| Setting | Default |
|---|---|
| **Check for updates** | On |

Admins only. Checks GitHub's public releases API once a day (sending only the
current Eddymeter version) and shows a dismissible banner when a newer release
is out. Turn it off to make zero outbound version checks. Eddymeter never
auto-updates; see [Upgrading](upgrading.md).

## Backup

Admins can download an encrypted configuration backup under **Settings →
Backup & restore** and restore it during the setup wizard on a new server. See
[Configuration backup](backup.md).

---

For the underlying endpoints, see [HTTP API](api.md#settings-storage-and-tls).
