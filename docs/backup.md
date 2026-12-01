# Configuration backup

A configuration backup is one file that holds everything you set up in
Eddymeter. Restore it in the setup wizard of a new install to move
Eddymeter to another server, or to rebuild a server you lost, without
setting everything up again.

## What a backup holds

- **Settings:** every section of [Settings](settings.md), including the
  audit log's retention and the reference data source with its account ID,
  license key, or token.
- **Users:** usernames, display names, roles, password hashes, and
  two-factor state: the TOTP key, the last code used, and the recovery
  codes' hashes. The setting that requires two-factor for everyone is
  included too.
- **Devices:** each device's address, name, status, and vendor, with its
  interfaces (names, roles, and the last SNMP names and speeds) and its SNMP
  settings and credentials.
- **Subnet labels** and their networks.
- **Saved views,** personal and shared.
- **The TLS certificate,** if you uploaded one, with its private key. A
  self-signed certificate isn't included; the new install has its own.

IDs are kept, so links to saved views and filters that refer to devices,
interfaces, and labels keep working after a restore.

A backup doesn't hold flow data or hourly totals, which can be very large
and age out anyway; sessions, so everyone signs in again after a restore;
the audit log's entries; or reference data, which the new install downloads
again.

## Download a backup

Admins download a backup from **Settings → Backup & restore**. Choose a passphrase of
at least 12 characters, type it twice, and select **Download backup**. The
file is named `eddymeter-backup-<date>.json`. Each download is recorded in
the [audit log](audit-log.md) as `backup.download`.

**Secrets are encrypted with the passphrase:** password hashes, two-factor
keys, SNMP communities and keys, the TLS private key, and the MaxMind license
key or IPinfo or IP2Location token. Without the passphrase, the file reveals none of them
and can't be restored, so keep the passphrase somewhere other than the file.
The rest of the configuration (device names and addresses, subnet labels,
usernames, and settings) is readable by anyone with the file, so store it
safely.

The server's own encryption key (`secret.key` in the data directory) is
never written to a backup. Eddymeter decrypts each secret with it and
encrypts it again with the passphrase, so the backup doesn't depend on the
old server.

A backup fails, with a message saying what to fix, if a secret can't be
decrypted with the server's key, for example after `secret.key` was
replaced: enter that SNMP community again, reset that user's two-factor, or
upload the certificate again, and download the backup once more.

## Restore a backup

A backup is restored only on a new install, in the first step of the
[setup wizard](setup-wizard.md), before the first admin account exists.
That way nothing has to be merged: the backup becomes the configuration.

1. Install Eddymeter on the new server and open it in a browser.
2. In the wizard's **Welcome** step, select **Restore a backup**.
3. Choose the backup file and enter its passphrase, then select **Check
   backup**. Eddymeter checks the whole file and shows what it holds: the
   version of Eddymeter that made it, when, and how many users, devices,
   interfaces, subnet labels, and saved views it has.
4. Select **Restore**. Then sign in with an account from the backup.

The restore is all or nothing: Eddymeter checks everything first and then
writes it in one database transaction, so a problem leaves the new install
as it was. The settings take effect at once: flow ports, retention, and an
uploaded TLS certificate, which new connections use right away. If the
backup's flow ports can't be opened on the new server, typically because
they name one of the old server's addresses, Eddymeter keeps listening on
its current ports, restores everything else, and says so; change the ports
in [Settings](settings.md#flow-collection) afterward. Setup is
marked as finished. Devices that sent flows to the new install before the
restore, and are still waiting for approval, are replaced by the backup's
devices; they appear again, as pending, when they next send flows.

The restore is recorded in the audit log as `restore.complete`.

A backup is refused if:

- **The passphrase is wrong.**
- **The file was changed** after it was downloaded, or is damaged. The
  passphrase also protects the rest of the file against changes, so an
  edited backup isn't restored. Changes to spacing and line breaks alone
  don't matter.
- **It was made by a newer version of Eddymeter** whose backup format this
  version doesn't know. Upgrade the new install first. Backups made by older
  versions are always accepted.
- **An admin account already exists.** Then setup is done, and restoring is
  no longer offered.
- **It is larger than 20 MB,** far more than any configuration needs.

After moving to a new server, point your routers' flow exports at it, and
update the address that SNMP polls if it changed.

## File format

The file is JSON:

```json
{
  "format": "eddymeter-config-backup",
  "version": 1,
  "eddymeter_version": "1.2.0",
  "created_at": "2026-01-02T03:04:05Z",
  "encryption": {
    "kdf": "argon2id", "salt": "…", "memory_kib": 65536, "iterations": 3,
    "parallelism": 4, "cipher": "aes-256-gcm", "key_check": "…"
  },
  "data": { "settings": {…}, "users": […], "devices": […], … },
  "secrets": "…"
}
```

- `version` is the version of the layout of `data` and `secrets`. A
  release that changes the layout raises it and converts older backups when
  it reads them.
- `data` is the configuration in plain JSON.
- `secrets` is the secrets as JSON, encrypted with AES-256-GCM. The key is
  derived from the passphrase with Argon2id, using the salt and parameters
  in `encryption`. The encryption also authenticates the header and `data`,
  so changing either makes the restore fail. `key_check` lets Eddymeter
  tell a wrong passphrase from a changed file.

## API

| Request | Who | Does |
|---|---|---|
| `POST /api/backup` | admins | `{"passphrase": "…"}`; returns the backup file as an attachment |
| `POST /api/setup/restore/check` | anyone, until the first account exists | `{"backup": "<the file's contents>", "passphrase": "…"}`; checks the backup and returns `{"summary": {…}}` |
| `POST /api/setup/restore` | anyone, until the first account exists | The same body; checks and restores the backup, and returns its summary |

The file's contents are sent as a JSON string, exactly as they were read.
Once an account exists, the restore endpoints return 409. Like creating the
first admin, they need no sign-in, are protected against cross-site
requests, and accept only JSON. Only one backup is made, checked, or
restored at a time; another request meanwhile gets 409.
