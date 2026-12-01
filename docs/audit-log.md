# Audit log

The audit log records who changed Flowalyzer's configuration, and when, along
with every sign-in and failed sign-in. Admins open it from **Audit log** in
the main navigation; viewers can't see it.

## What an entry holds

| Column | Holds |
|---|---|
| Time | When it happened, shown in the organization's time zone |
| User | The account's username, copied when the entry is written, so entries keep naming the user after the account is deleted. For a failed sign-in, the account whose username was tried; it is empty when no account has that username, because people sometimes type a password into the username box |
| Action | A stable code such as `device.approve`; see below |
| Details | A short description of the change, and what it was made to, such as "device 3" |
| Address | The address the request came from: the connection's remote address, the same one sign-in throttling uses. Flowalyzer is meant to be reached directly; behind a reverse proxy, every entry shows the proxy's address |

Entries never contain secrets. Passwords, two-factor keys and codes,
recovery codes, SNMP communities and keys, and TLS private keys are never
written; an entry says only that one was set or replaced. A settings change
lists each changed setting with its old and new value, except that a setting
whose name contains "key", "secret", "password", "token", "community", or
"credential" is listed as changed without its values.

Only changes that succeed are recorded, except failed sign-ins. Saving a
settings section without changing anything records nothing, nor does
accepting suggested interface roles when there are none. If an entry
can't be written, for example because PostgreSQL is briefly unreachable,
the change still takes effect and the failure is logged.

## Actions

| Action | Recorded when |
|---|---|
| `auth.login` | Someone signs in, with or without two-factor |
| `auth.login_failed` | A sign-in fails because of an unknown username, a wrong password, or a wrong two-factor code. Attempts refused because of [throttling](architecture.md#accounts-and-security) are not recorded, so a flood of them can't fill the log |
| `auth.password_change` | Users change their own password |
| `auth.two_factor_enable`, `auth.two_factor_disable` | Users turn their own two-factor on or off |
| `auth.recovery_codes` | Users replace their own recovery codes |
| `auth.two_factor_policy` | An admin requires two-factor for everyone, or stops requiring it |
| `user.create`, `user.update`, `user.delete` | An admin adds a user (including the first admin, at setup), changes a user's role or display name, or deletes a user |
| `user.password_reset`, `user.two_factor_reset` | An admin resets another user's password or two-factor, on the Users page or with the [`flowalyzer admin` commands](troubleshooting.md#locked-out); the user of a command-line reset is **command line** |
| `settings.organization`, `settings.retention`, `settings.collection`, `settings.reference_data`, `settings.export`, `settings.updates`, `settings.audit` | An admin changes a section of the [settings](settings.md) |
| `tls.upload`, `tls.revert` | An admin uploads a TLS certificate, or reverts to a self-signed one |
| `device.approve`, `device.rename`, `device.ignore`, `device.unignore`, `device.vendor`, `device.delete` | An admin manages a device |
| `interface.rename`, `interface.role`, `interface.role_clear`, `interface.accept_suggestions` | An admin names an interface, sets or clears its role, or accepts the suggested roles |
| `subnet_label.create`, `subnet_label.update`, `subnet_label.delete`, `subnet_label.add_network`, `subnet_label.remove_network` | An admin changes a subnet label |
| `snmp.save`, `snmp.delete` | An admin saves or removes a device's SNMP settings. Testing SNMP settings is not recorded |
| `backup.download` | An admin downloads a [configuration backup](backup.md) |
| `restore.complete` | A configuration backup is restored in the setup wizard. No one is signed in yet, so the entry has no user |
| `saved_view.create`, `saved_view.update`, `saved_view.delete`, `saved_view.share`, `saved_view.unshare` | Someone saves, changes, deletes, shares, or unshares a shared Explore view. Personal views are not recorded |

## Filtering and paging

Entries are listed newest first, 50 at a time; **Show older entries** loads
the next 50. Filter by:

- **User:** a username, matched exactly, ignoring letter case. The box
  suggests current users; type the name of a deleted user to see their
  entries.
- **Action:** a kind of action, such as Devices (`device.`) or Failed
  sign-ins (`auth.login_failed`).
- **Time:** the last hour, day, week, 30 days, 90 days, or year.

## Retention

Entries are kept for 365 days by default. Change it under **Audit log** on
the [Settings](settings.md#audit-log) page, from 1 to 3,650 days. Older
entries are deleted when Flowalyzer starts and then every hour.

## API

| Request | Who | Does |
|---|---|---|
| `GET /api/audit-log` | admins | A page of entries, newest first |

Query parameters, all optional:

| Parameter | Meaning |
|---|---|
| `actor` | Username, matched exactly, ignoring letter case |
| `action` | Action prefix, such as `device.` or `auth.login` |
| `since`, `until` | RFC 3339 times; `until` is exclusive |
| `limit` | Page size, 50 by default, at most 500 |
| `cursor` | The `next_cursor` of the previous page |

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

`actor_id` is null for entries without a signed-in user, such as failed
sign-ins, and `client_addr` is empty when the address is unknown.
`next_cursor` is empty on the last page. Invalid parameters get HTTP 400.
