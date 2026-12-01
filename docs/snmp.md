# SNMP polling

SNMP polling is optional. When enabled on a device, Eddymeter reads interface
names (`ifName` / `ifDescr`), descriptions (`ifAlias`), and speeds
(`ifHighSpeed` / `ifSpeed`) so reports display readable labels like
`ether1 – ISP uplink` without typing them manually.

## Setting it up

Open **Devices**, select a device, and open the **SNMP & setup** tab (admins
only):

| Setting | Notes |
|---|---|
| **Poll this device** | Turns periodic polling on (you can save and test while off) |
| **Version** | **SNMPv3** (recommended) or **SNMP v2c** |
| **Community** | v2c community string |
| **Security level** | SNMPv3: *authPriv* (recommended), *authNoPriv*, or *noAuthNoPriv* |
| **Authentication / Privacy** | SNMPv3 algorithms (e.g., SHA-256 and AES) with keys of at least 8 characters. For AES-192/256, try the **-C** variant if your device uses Cisco-style key derivation. |
| **Port** | Default `161` |
| **Address** | Leave blank to poll the exporter's source IP; set it only if the device answers SNMP on a different address (for example, a MikroTik `src-address`). |

Click **Test** to poll the device once using the current form values without
saving. For device types whose guide writes commands, such as MikroTik
routers, the page also generates ready-to-paste commands that turn on SNMP
with these settings (see
[MikroTik RouterOS](exporters/mikrotik-routeros.md#snmp-optional)); set the
device's type in its **Setup** card to see them.

## How polling works

- Approved devices with polling enabled are polled immediately on save and
  every **15 minutes** afterward (2-second timeout, 3 retries).
- The device page shows last poll time, interfaces found, and any error.
- **Manual names always win:** Eddymeter displays your custom name first, then
  the SNMP name + description, then the interface number.
- SNMP descriptions and names also feed
  [suggested interface roles](interfaces.md#suggested-roles) (never
  overriding a role you set manually).
- Disabling SNMP keeps names already discovered.

## Credentials security

SNMP communities and SNMPv3 keys are encrypted at rest in PostgreSQL using
`secret.key` (stored in the `eddymeter-data` volume—see
[Where data is kept](installation.md#where-data-is-kept)) and are never sent
back to the browser. Leaving credential fields blank keeps the stored values;
changing the polled address or SNMPv3 user requires re-entering them so
secrets cannot be redirected to another host.
