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

## Detecting the device's vendor

Each poll also reads the device's `sysObjectID` and `sysDescr` (from
SNMPv2-MIB, in one extra request). The enterprise number in `sysObjectID`
names the vendor, and `sysDescr` tells a vendor's operating systems apart,
such as Cisco IOS and IOS XE. The **Setup** card on the **SNMP & setup** tab
shows what Eddymeter detected:

- If the device has no type yet and the detected vendor has a
  [device guide](devices.md), the card suggests that type, and admins set it
  with **Set type to …**. That's the same as picking the type in the card's
  **Device type** picker, so it is recorded in the audit log, and a guide
  that recommends deriving direction from addresses then suggests that on
  the **Interfaces** tab.
- Eddymeter never changes a device's type by itself. If the device already
  has a type, the detected vendor is shown for information only.
- A device that doesn't let Eddymeter read the system group still polls
  normally, without detection. A failed poll keeps the last detected vendor;
  saving the SNMP settings clears it until the next poll.

Eddymeter recognizes these vendors; those in bold have a guide:

| Vendor | Recognized as |
|---|---|
| MikroTik | **MikroTik RouterOS**, MikroTik SwOS |
| Ubiquiti | **Ubiquiti EdgeOS**, Ubiquiti UniFi |
| Software routers and firewalls | **OpenWrt**, **OPNsense**, **pfSense**, **VyOS**; otherwise Linux or FreeBSD |
| Cisco | Cisco IOS, IOS XE, IOS XR, NX-OS, ASA, Firepower; Cisco Meraki |
| Others | Fortinet FortiGate, Juniper Junos, Arista EOS, Palo Alto Networks, SonicWall, Sophos, HPE Aruba, Ruckus ICX |
| TP-Link | **TP-Link Omada switch** (JetStream or Omada in `sysDescr`); other TP-Link devices |

OpenWrt, OPNsense, and pfSense answer SNMP with general-purpose agents
(net-snmp, or FreeBSD's bsnmpd on pfSense) that identify the system as
Linux or FreeBSD. Eddymeter recognizes them only when `sysDescr` contains
their name, for example in the host name; otherwise it shows Linux or
FreeBSD and suggests no type. The table that maps vendors to guides is
`internal/snmp/vendors.go`.

Eddymeter doesn't guess the vendor from flow data: NetFlow and IPFIX
headers carry no vendor, sFlow names only the agent's address, and
vendor-specific fields appear only on some devices, so their absence says
nothing.

`GET /api/devices/{id}/snmp` returns the detection as `detected`:
`vendor` (`""` if unrecognized), `guide` (the guide's ID, or `""`),
`sys_object_id`, and `sys_descr`; it is `null` until a poll reads them.

## Credentials security

SNMP communities and SNMPv3 keys are encrypted at rest in PostgreSQL using
`secret.key` (stored in the `eddymeter-data` volume—see
[Where data is kept](installation.md#where-data-is-kept)) and are never sent
back to the browser. Leaving credential fields blank keeps the stored values;
changing the polled address or SNMPv3 user requires re-entering them so
secrets cannot be redirected to another host.
