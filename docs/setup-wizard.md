# First-run setup wizard

The first time you open `https://<server>:8443/`, Eddymeter walks you through
initial setup in the browser. It takes a few minutes, and every choice can be
changed later in **Settings** or on the **Devices** page.

> **Note:** Until you upload your own certificate in
> [Settings](settings.md#tls-certificate), Eddymeter uses a self-signed
> certificate—accept the browser prompt to continue.

## What the wizard sets up

| Step | What you do |
|---|---|
| **1. Welcome** | Reviews a quick health check (PostgreSQL, ClickHouse, RAM, and free disk space). On a fresh install, you can also jump straight to [restoring a backup](#restoring-a-backup). |
| **2. Admin account** | Creates the first admin account and signs you in. Add more admins or read-only viewers later on the **Users** page. |
| **3. Organization** | Sets your organization name and display time zone (pre-filled from your browser). |
| **4. Collection** | Confirms the UDP flow ports (`2055`, `4739`, `6343`) and retention (30 days for flow records, 365 days for hourly totals). See [Storage](settings.md#storage). |
| **5. Reference data** | Downloads free AS and country data (DB-IP Lite works with no account; MaxMind GeoLite, IPinfo Lite, and IP2Location LITE are also supported). Works offline too—AS and country fields simply show as unknown. |
| **6. Add your first device** | Shows the guide for the device type you choose, with this server's IPs and active flow ports filled in (ready-to-paste commands for MikroTik RouterOS). As soon as a router sends flows, approve it and give it a name. |
| **7. Interfaces** | Confirms each interface's role (**WAN** for internet, **LAN** for internal networks). Eddymeter suggests roles automatically—click **Accept all suggestions** once interfaces appear (usually within a minute). |
| **8. Done** | Reviews your setup and opens Eddymeter. |

Progress is saved after each step. If you close the browser and return later,
signing in as an admin resumes right where you left off.

## Skipping steps

If your router isn't ready to export flows yet, click **Skip for now** on
**Add your first device** or **Interfaces** and finish setup. A banner at the
top of Eddymeter will remind admins to complete those steps—or you can add
devices on the **Devices** page and assign interface roles whenever you're
ready.

## Restoring a backup

Moving Eddymeter to a new server? On Step 1 (**Welcome**), choose **Restore a
backup** instead of setting up from scratch:

1. Upload a [configuration backup](backup.md) downloaded from **Settings → Backup & restore** and enter its passphrase.
2. Click **Check backup** to inspect what it contains.
3. Click **Restore**, then sign in with an account from the backup.

Restore is only available before the first admin account is created, so a
backup never has to be merged with an existing configuration. See
[HTTP API](api.md#setup-and-backup) if you are automating setup checks or
restores.
