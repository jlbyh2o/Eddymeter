# Audit log

The **Audit log** records sign-ins, failed sign-ins, and configuration changes.
Only admins can view it (from **Audit log** in the sidebar).

Secrets—passwords, 2FA keys and codes, SNMP communities/keys, TLS private
keys, and reference-data tokens—are never recorded in audit entries.

## Filtering entries

Entries load newest first, 50 at a time (**Show older entries** loads more).
Filter by:

- **User:** exact username (case-insensitive; includes deleted accounts)
- **Action:** action category or specific event (for example, `device.` or
  `auth.login_failed`)
- **Time:** last hour, day, week, 30 days, 90 days, or year

Each row records the **Time**, **User**, **Action** code, **Details**, and
client **Address** (the direct connection IP—behind a reverse proxy, this
shows the proxy's address).

## Retention

Audit entries are kept for **365 days** by default. Change this (1 to 3,650
days) under [Settings → Audit log](settings.md#audit-log).

<details>
<summary>Full list of recorded action codes</summary>

| Action | Recorded when |
|---|---|
| `auth.login` | Successful sign-in (with or without 2FA) |
| `auth.login_failed` | Unknown username, wrong password, or wrong 2FA code (throttled attempts are omitted; see [throttling](architecture.md#accounts-and-security)) |
| `auth.password_change` | User changes their own password |
| `auth.two_factor_enable`, `auth.two_factor_disable`, `auth.recovery_codes` | User changes their own 2FA or regenerates recovery codes |
| `auth.two_factor_policy` | Admin toggles mandatory 2FA |
| `user.create`, `user.update`, `user.delete` | Admin creates, updates, or deletes a user |
| `user.password_reset`, `user.two_factor_reset` | Admin resets a user's password or 2FA (UI or [`eddymeter admin` CLI](troubleshooting.md#locked-out)) |
| `settings.*` (`organization`, `retention`, `collection`, `reference_data`, `export`, `updates`, `audit`) | Admin saves changes to a [Settings](settings.md) section |
| `tls.upload`, `tls.revert` | Admin uploads a TLS certificate or reverts to self-signed |
| `device.*` (`approve`, `rename`, `ignore`, `unignore`, `vendor`, `delete`) | Admin manages a device |
| `interface.*` (`rename`, `role`, `role_clear`, `accept_suggestions`) | Admin updates interface names or roles |
| `subnet_label.*` (`create`, `update`, `delete`, `add_network`, `remove_network`) | Admin manages subnet labels |
| `snmp.save`, `snmp.delete` | Admin saves or removes a device's SNMP settings |
| `backup.download`, `restore.complete` | Admin downloads a [backup](backup.md) or a backup is restored during setup |
| `saved_view.*` (`create`, `update`, `delete`, `share`, `unshare`) | Shared Explore view changes (personal views are not logged) |

</details>

For querying entries programmatically, see [HTTP API](api.md#audit-log).
