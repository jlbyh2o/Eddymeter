# Subnet labels

Subnet labels give your networks friendly names, such as "Accounting" for
`10.0.20.0/24` or "Guest WiFi" for `192.168.50.0/24` and
`2001:db8:50::/48`. Reports show the label next to addresses, so
`10.0.20.15` reads as "10.0.20.15 (Accounting)".

Labels are applied when a report runs, not when traffic is stored. Adding,
renaming, or changing a label also changes how past traffic is shown.

## Managing labels

Open **Subnet labels** in the main navigation. Everyone who can sign in can
see the labels and test addresses; only admins can add, edit, or delete them.

Each label has:

- **Name:** unique, ignoring letter case ("Accounting" and "accounting" are
  the same name). Up to 100 characters.
- **Description:** optional, up to 500 characters.
- **Networks:** one or more IPv4 or IPv6 networks in CIDR form. A label can
  mix both, for example `10.0.20.0/24` and `2001:db8:20::/48`.

Networks are stored in one canonical form:

| You enter | Stored as | Why |
|---|---|---|
| `10.0.20.15/24` | `10.0.20.0/24` | The host bits are cleared. |
| `10.0.20.15` | `10.0.20.15/32` | A single address is a one-address network. |
| `::ffff:10.0.20.0/120` | `10.0.20.0/24` | IPv4-mapped IPv6 networks are stored as IPv4. |

IPv6 zones (`fe80::%eth0/64`) and IPv4-mapped networks shorter than `/96`
are rejected.

Each label has a permanent ID. Renaming a label keeps its ID, so saved
filters and views that use the label keep working and show the new name.
Deleting a label removes it from reports, including past traffic.

## Overlapping networks

A network can belong to only one label, but networks of different labels may
overlap. An address gets the label of the **most specific** network that
contains it. With these labels:

| Label | Network |
|---|---|
| Office | `10.0.0.0/8` |
| Accounting | `10.0.20.0/24` |
| Printer | `10.0.20.9/32` |

- `10.0.20.15` is labeled Accounting.
- `10.0.20.9` is labeled Printer.
- `10.0.30.1` is labeled Office.
- `192.0.2.1` has no label.

IPv4 and IPv6 are separate: `0.0.0.0/0` covers every IPv4 address and no
IPv6 address.

Use **Test an address** on the Subnet labels page to see which label an
address gets and which other labeled networks it is also within.

## Labels in filters

Filters (part of the upcoming Explore page) can use labels in two ways.
Given the labels above:

- `src.subnet = "Office"` matches sources whose label is Office, which
  excludes `10.0.20.15` because its label is Accounting.
- `src.addr within "Office"` matches every source inside any of Office's
  networks, including `10.0.20.15`.

`src.subnet = none` matches sources without a label. Label names are matched
ignoring letter case.

## API

The web UI uses these endpoints, which scripts can use too. Reads need a
signed-in user; changes need an admin.

| Method and path | Purpose |
|---|---|
| `GET /api/subnet-labels` | List labels with their networks. |
| `POST /api/subnet-labels` | Create a label: `{"name", "description", "cidrs": [...]}`. |
| `GET /api/subnet-labels/{id}` | Get one label. |
| `PATCH /api/subnet-labels/{id}` | Change any of `name`, `description`, or `cidrs` (replaces all networks). |
| `DELETE /api/subnet-labels/{id}` | Delete a label. |
| `POST /api/subnet-labels/{id}/cidrs` | Add one network: `{"cidr": "10.0.21.0/24"}`. |
| `DELETE /api/subnet-labels/{id}/cidrs/{cidr}` | Remove one network, for example `.../cidrs/10.0.21.0/24`. |
| `GET /api/subnet-lookup?address=10.0.20.15` | The labeled networks containing an address, most specific first. |

Invalid input returns `400`, a name or network already used by another label
returns `409`, and an unknown label returns `404`, each with an `error`
message.
