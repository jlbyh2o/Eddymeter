# Configuration backup

A configuration backup saves your entire Eddymeter setup into a single
passphrase-encrypted file so you can move to a new server or rebuild after
hardware failure without reconfiguring anything.

## What's included

- **Included:** all [Settings](settings.md) (including reference-data keys),
  users (password hashes and 2FA state), devices (with their type,
  traffic direction setting, and dismissed internal-network suggestions),
  interfaces, SNMP settings and credentials,
  subnet labels (with their internal flag), personal and shared saved views,
  and any uploaded TLS certificate + private key. Internal IDs are preserved so saved
  views and filters keep working.
- **Not included:** flow records and hourly totals, active browser sessions
  (users sign in again), audit log entries, and downloaded AS/country
  databases (the new server downloads them automatically).

## Download a backup

1. Open **Settings → Backup & restore** (admins only).
2. Enter and confirm a passphrase (at least 12 characters).
3. Click **Download backup** to save `eddymeter-backup-<date>.json`.

Secrets (password hashes, 2FA keys, SNMP credentials, TLS private key, and
reference-data tokens) are re-encrypted with your passphrase—the backup does
not depend on the old server's `secret.key`. Non-secret configuration (device
names, IPs, labels, settings) is stored in plain JSON inside the file, so
store both the file and passphrase securely.

## Restore a backup

Backups are restored on a **fresh install** before the first admin account is
created:

1. Start Eddymeter on the new server and open `https://<server>:8443/`.
2. On Step 1 (**Welcome**) of the [setup wizard](setup-wizard.md), click
   **Restore a backup**.
3. Select the backup file, enter its passphrase, and click **Check backup** to
   preview what it contains.
4. Click **Restore**, then sign in with an account from the backup.

Restores are all-or-nothing (written in a single transaction) and take effect
immediately. If a flow port bound to the old server's IP can't open on the new
host, Eddymeter restores everything else and keeps listening on its current
ports so you can update them in [Settings](settings.md#flow-collection).

After restoring on a new host, remember to point your routers' flow exports
and SNMP rules at the new server's IP address.

> **When a backup is refused:** wrong passphrase, modified or corrupted file,
> backup created by a newer version of Eddymeter (upgrade the new server
> first), or an admin account already exists on the target install.

<details>
<summary>Backup file format and encryption</summary>

Backups are JSON files (`format: "eddymeter-config-backup"`, max 20 MB) with
plain `data` and an AES-256-GCM encrypted `secrets` payload whose key is
derived from your passphrase via Argon2id. The GCM authenticated data covers
both the header and `data`, so tampering with any field causes restore to
fail. Backups from older Eddymeter versions are upgraded automatically on
restore.

</details>

For automated backups and restores, see [HTTP API](api.md#setup-and-backup).
