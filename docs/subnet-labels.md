# Subnet labels

Subnet labels give your internal networks friendly names—such as **Accounting**
for `10.0.20.0/24` or **Guest WiFi** for `192.168.50.0/24` and
`2001:db8:50::/48`—so reports read `10.0.20.15 (Accounting)` instead of bare IP
addresses.

Labels are applied at query time, so adding, renaming, or editing a label
updates past reports immediately.

## Managing labels

Open **Subnet labels** in the sidebar. Anyone signed in can view labels and
test addresses; only admins can create, edit, or delete them.

Each label has:

- **Name:** unique (case-insensitive), up to 100 characters
- **Description:** optional, up to 500 characters
- **Networks:** one or more IPv4 or IPv6 CIDRs (single IPs like `10.0.20.15`
  are normalized to `/32`, and host bits on networks like `10.0.20.15/24` are
  cleared to `10.0.20.0/24`)
- **Internal network:** on by default. For devices that
  [derive direction from addresses](interfaces.md#direction-from-addresses),
  hosts in an internal network are your own, and hosts in a label's networks
  that aren't internal are remote, even with private addresses (the most
  specific network decides). Turn it on for a public block your business
  owns, and off for a label that names a remote site or service. Labels that
  aren't internal are marked **External** in the list. Devices that use
  interface roles ignore it. For devices that derive direction from
  addresses, the device's health card
  [suggests public LAN prefixes](devices.md#suggested-internal-networks),
  such as the IPv6 prefix your provider delegates, and creates the label
  with **Add as internal network**.

Renaming a label preserves its internal ID, so saved filters and views keep
working with the new name.

## Overlapping networks

Different labels may overlap; an address gets the **most specific** matching
label:

| Label | Network | Example match |
|---|---|---|
| **Office** | `10.0.0.0/8` | `10.0.30.1` → Office |
| **Accounting** | `10.0.20.0/24` | `10.0.20.15` → Accounting |
| **Printer** | `10.0.20.9/32` | `10.0.20.9` → Printer |

Use **Test an address** on the Subnet labels page to check which label an IP
receives and which broader labels also contain it.

## Using labels in filters

On the [Explore](explore.md) page, labels work in two ways:

- `internal.subnet = "Office"` matches hosts whose most specific label is
  **Office** (excludes `10.0.20.15`, which is labeled **Accounting**).
- `internal.host within "Office"` matches every host anywhere inside Office's
  CIDRs (includes `10.0.20.15`).
- `internal.subnet = none` finds hosts that don't match any subnet label.

For programmatic management, see [HTTP API](api.md#subnet-labels).
