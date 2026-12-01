# SNMP polling

Flowalyzer can read interface names, descriptions, and speeds from your
devices over SNMP, so reports say "ether1 – ISP uplink" without anyone typing
names in. SNMP is optional: everything works without it, and names can
always be entered by hand.

## Setting it up

Open **Devices**, select a device, and fill in the **SNMP** section (admins
only):

| Setting | Notes |
|---|---|
| **Poll this device** | Turns periodic polling on. Settings can be saved and tested with it off. |
| **Version** | SNMP v2c, with a community, or SNMPv3, with a user. |
| **Community** | v2c only. |
| **Security level** | SNMPv3: *noAuthNoPriv* (user name only), *authNoPriv* (authentication), or *authPriv* (authentication and encryption, recommended). |
| **Authentication** | SNMPv3: SHA, SHA-224, SHA-256, SHA-384, SHA-512, or MD5 (obsolete), with a key of at least 8 characters. |
| **Privacy** | SNMPv3 *authPriv*: AES, AES-192, AES-256, or DES (obsolete), with a key of at least 8 characters. AES-192 and AES-256 come in two variants that derive keys differently: plain (as in Net-SNMP) and **-C** (as on Cisco devices). If one fails, try the other, or AES. |
| **Port** | 161 unless the device uses another. |
| **Address** | Leave empty to poll the address the device exports flows from; set it if the device answers SNMP on another address (for example, a MikroTik router with an SNMP `src-address` answers only on that address). |

**Test** polls the device once with what is in the form, saved or not, and
lists the interfaces it found, or says what went wrong: no response (wrong
address, port, or community, or SNMP is off or doesn't allow this server),
or rejected SNMPv3 credentials. Testing stores nothing.

For a MikroTik router, the section also shows RouterOS commands that turn on
read-only SNMP for this server's address only. See
[MikroTik RouterOS](exporters/mikrotik-routeros.md#snmp-optional).

## Credentials are kept secret

The community and the SNMPv3 keys are encrypted before they are stored in
PostgreSQL, with a key that Flowalyzer generates on first start and keeps in
its data directory (`secret.key`), not in the database. They are never sent
back to the browser: the form shows that a value is set, and leaving a field
empty keeps the stored value. A stored value is only used with the address
(and, for SNMPv3, the user) it was saved with, so changing the address
means entering the community or keys again; otherwise they could be sent
to another host.

Back up the key file along with the database. If it is lost, Flowalyzer
can't decrypt the stored credentials; the device page then says so, and
entering them again fixes it.

## Polling

- Every 15 minutes, Flowalyzer polls each approved device that has polling
  on, up to four devices at a time. A device is also polled right after its
  settings are saved.
- Each request waits up to 2 seconds for a response and is tried three
  times, so an unreachable device fails within seconds.
- The device page shows when the device was last polled, how many
  interfaces were found, when polling last succeeded, and the error if the
  latest poll failed.
- Pending and ignored devices are not polled; their interfaces come from
  flows only after approval.

Each poll reads these IF-MIB columns:

| Column | Used as |
|---|---|
| `ifName` (or `ifDescr` if the device has no `ifName`) | The interface's name |
| `ifAlias` | Its description, the comment an admin set on the device |
| `ifHighSpeed` (or `ifSpeed`) | Its speed |

## How SNMP names are used

- **A name you type always wins.** An interface shows the name an admin gave
  it, else its SNMP name, else its number. Reports add the description:
  "ether1 – ISP uplink". Filters match either the name or the description.
- **Interfaces found by SNMP are listed** on the device page even before
  they carry flows, such as unused ports. Interfaces that haven't carried
  traffic don't count toward the *Totals may be wrong* warning, because they
  can't affect totals. An interface that disappears from the device is
  removed if it never carried flows and has no name or role from an admin;
  otherwise it stays, without SNMP data.
- **Roles.** The description, then the SNMP name, feed the suggested roles,
  so an `ifAlias` such as "ISP uplink" or "Guest WiFi" suggests WAN or LAN
  (see [Suggested roles](interfaces.md#suggested-roles)). A role an admin set
  is never changed.
- Turning polling off, or removing the SNMP settings, keeps the names
  already read.

Everyone who can sign in can see a device's SNMP status and settings, except
the community and keys; only admins can change or test them.
