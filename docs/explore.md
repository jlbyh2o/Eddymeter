# Explore

The Explore page answers "who is using the network, and for what?" Open it
from the navigation, or from any widget on the [dashboard](dashboard.md). It
shows traffic over time (or how it flows between dimensions, as a Sankey
diagram) and a table of the top talkers for a time range, a filter, and the
dimensions you group by.

![Explore: traffic over time grouped by direction, with a table of totals](images/explore-light.webp#gh-light-mode-only)
![Explore: traffic over time grouped by direction, with a table of totals](images/explore-dark.webp#gh-dark-mode-only)

Everything on the page is in the URL, so you can bookmark a view or paste a
link into a ticket or chat. To keep a view in Flowalyzer itself, save it
(see [Saved views](#saved-views)).

## Time range

Pick a preset (last 15 minutes, hour, 6 hours, 24 hours, 7 days, or 30
days) or a custom range. Presets refresh every minute. Drag across the chart
to zoom in on part of it; **Back to …** returns to the preset.

Times are shown in the organization's time zone (see
[Settings](settings.md)), or in your browser's time zone if none is set. A
custom range is entered in that time zone too.

### Resolution

Flowalyzer keeps two kinds of flow data, and each report picks one
automatically:

- **Flow records**, one per record an exporter sent, kept for the flow
  retention period (30 days by default). Ranges of up to 48 hours read
  them, with buckets as small as a minute.
- **Hourly totals**, which add up bytes, packets, and flow records per hour
  for each combination of device, interfaces, addresses (as received and
  post-NAT), service port, protocol, AS, country, and VLAN. They are kept for
  the hourly retention period (365 days by default). Ranges longer than 48
  hours read them, and so does any range that starts before the oldest flow
  record kept, however short.

A report that reads hourly totals says **Hourly data** next to the chart's
time range. Its range is widened to whole hours and its chart buckets are at
least an hour. Totals are the same as from flow records over the same
hours.

Hourly totals don't keep client ports, post-NAT ports, TCP flags, MAC
addresses, or the size of individual records. A report that filters or
groups by one of those (such as `dst.port` or `tcp.flags`) always reads flow
records, whatever its range, so a range that starts before the oldest record
kept is shortened, with a notice naming the field. Every other field,
including derived ones such as direction, internal host, remote AS, and
subnet labels, works at both resolutions. The field catalog marks which
fields hourly totals have (see [filter-language.md](filter-language.md)).

A range that starts before the oldest hourly total kept is shortened to the
hourly retention period, with a notice. Raw CSV exports always read flow
records.

## Filter

The filter bar shows the filter as chips. Chips are combined with **and**;
a dashed box holds chips combined with **or**.

- **Add filter** picks a field, an operator, and one or more values. Values
  autocomplete with friendly names first: AS names, countries, services,
  devices, interfaces, and subnet labels.
- Click a chip to change it, **or** to add an alternative to it, and **×** to
  remove it.
- **Text** switches to the text form of the same filter, for example
  `direction = outbound and remote.as = "Cloudflare"`. Text mode completes
  field names, operators, and values as you type (Tab to accept, Enter to
  apply) and points at mistakes with a suggested fix.
- Parts of a filter the chips can't show, such as `not (a or b)`, appear as a
  read-only text chip; click it to edit them as text.

Switching between chips and text never changes what the filter matches. See
[filter-language.md](filter-language.md) for every field and operator.

The direction buttons above the chart are shortcuts for a `direction`
condition: **Internet** shows outbound and inbound traffic only, which is
what "internet usage" means; **All** removes the condition.

## Group by, metric, and top N

- **Group by** one or more dimensions (up to four), such as internal host,
  remote AS, service, country, device, interface, or direction. Without any,
  the page shows total traffic.
- **Metric:** bits per second, bytes, packets, or flow records. For bits per
  second, the table shows the average rate over the range.
- **Top N:** how many groups to show (10 by default). Everything else is
  summed as **Other**.

## Chart and table

The chart shows the top groups and Other, stacked or as lines. It colors up
to eight groups; any more are added to Other in the chart, while the table
still lists them.

### Sankey diagram

**Sankey** shows how traffic flows between the group-by dimensions instead
of over time, for example internal host → service → remote AS. Each
dimension is a column, in group-by order, and each band's width is its share
of the metric over the whole range (for bits per second, the average rate).

- It needs at least two group-by dimensions and uses the first three; with
  more, it says which three it shows and adds up the rest.
- It is drawn from the same top N groups as the table, with the same
  friendly names. Everything outside the top N flows through an **Other**
  node in each column.
- The same value in two columns, such as an address that is both a source
  and a destination, is a separate node in each.
- Hover a node or band to see its value and share of the total. **Click a
  node** to filter by its value; **click a band** to filter by the values at
  both of its ends. Other can't be added to a filter, so a band from Other
  filters by its other end only.
- The largest values in each column get their own color, as in the time
  chart; the rest, and Other, are gray.

The table lists each group with its share of the total, plus bytes, packets,
and flow records. Click a column heading to sort. Values show friendly names
next to raw values, such as `AS13335 Cloudflare`, `443 (HTTPS)`, or
`10.0.20.15 (Accounting)`.

**Click a value** to add it to the filter, for example
`internal.host = 10.0.20.15`. **Alt-click** excludes it instead
(`internal.host != 10.0.20.15`).

## Counting each conversation once

Every record has a direction derived from the roles of its input and output
interfaces: outbound, inbound, internal, router, transit, ignored, or
unknown (see [Interfaces and roles](interfaces.md)). Reports show all
directions, labeled, so internet, internal, and router traffic can be viewed
separately or together.

By default, records on interfaces marked **ignore** are left out. Turn on
**Include ignored interfaces** to count every record as exported, for
troubleshooting.

If any traffic is on an interface without a role, its direction is unknown
and the page warns that totals may be wrong, with links to the devices whose
interfaces need a role.

## Export

The **Export** menu downloads what the page shows as a CSV file. Anyone
signed in, viewers included, can export.

- **Summary (CSV)** is the table: the same groups, filter, time range,
  metric, and top N, in the report's order, then the **Other** and **Total**
  rows. Each group-by dimension has two columns: the raw value (such as
  `13335` or `10.0.20.15`) and its friendly name (such as `Cloudflare` or
  `Accounting`). Then come the metric (`avg_bps` for bits per second, the
  average over the range), its share of the total as a `percent`, and the
  byte, packet, and flow record counts. The `rank` column is the group's
  position, or `Other` or `Total`.
- **Raw flows (CSV)** has the individual flow records that match the filter
  and time range, oldest first, with one row per record: times
  (`time_received` in UTC and `time_received_local` in the organization's
  time zone, both ISO 8601; `flow_start` and `flow_end` as the exporter
  reported them), device ID and name, input and output ifIndex and interface
  name (`router` for the device itself), the derived direction, addresses
  (IPv4 addresses as IPv4) and ports, post-NAT addresses and ports when the
  exporter sends them, protocol number and name, service port and name, TCP
  flags, source and destination AS numbers and names, country codes and
  names, bytes, packets, and the sampling rate. Records on ignored interfaces
  are left out unless **Include ignored interfaces** is on.

A raw export stops at the row limit set in [Settings](settings.md#export)
(1,000,000 records by default). The menu shows the limit and how many
records match; after a raw export starts, the page says whether the file has
every matching record or only the first ones up to the limit. To export the
rest, narrow the time range or the filter.

Exports use the time range of the report on screen, so a file matches the
table even for a preset range that has moved on since. Raw exports are
streamed from the database to your browser, so even a large one uses little
memory on the server; they may run for up to 10 minutes.

Files are UTF-8 CSV (RFC 4180, no byte order mark). Names come from devices,
interfaces, labels, and reference data, so a name that starts with `=`, `+`,
`-`, `@`, a tab, or a carriage return gets a leading apostrophe, which keeps
a spreadsheet from running it as a formula.

## Saved views

The **Views** menu next to the time range saves the page under a name: the
filter, time range, group-by dimensions, metric, top N, chart type, and the
ignored-interfaces toggle, as they are in the URL. Settings left at their
defaults are saved too, so a view stays the same if a later release changes
a default. A relative range
such as **Last 7 days** stays relative, so the view always shows the last
seven days; a custom or zoomed-in range stays fixed.

The menu lists **My views**, the views you saved, and **Shared**, the views
other users shared with everyone. Pick one to open it. While a view is open,
the button shows its name, and a dot (•) when the page no longer matches
what was saved. The URL then carries the view's ID (`view=`) along with the
settings, so a copied link opens the same settings and the same view.

- **Save “name”** saves the page over the open view.
- **Save view…** (or **Save as new view…** while a view is open) saves the
  page as a new view, shared with everyone if you tick **Share with
  everyone**.
- **Rename…**, **Share with everyone** or **Stop sharing**, and **Delete…**
  change the open view. Deleting asks first. Only a view's owner can share
  it or stop sharing it.

A view is **personal**, seen only by the user who saved it, or **shared**,
seen by every user. View names must be unique among one user's views,
ignoring letter case; different users can use the same name.

Who can change a view:

| | Own views | Others' shared views | Others' personal views |
|---|---|---|---|
| Viewer | Everything | Open, or save a copy | Not visible |
| Admin | Everything | Rename, save over, or delete; not stop sharing | Not visible |

When a user account is deleted, that user's personal views are deleted with
it. Their shared views stay shared, listed as by a deleted user, and admins
can still rename, update, or delete them.

A link with the ID of a view you can't open (deleted, no longer shared, or
someone else's personal view) opens its settings without the view.

Each user can have up to 1,000 saved views, and a view's settings can take up
to 16 KB.

## Limits

Each report has limits on run time, memory, and the number of groups, so one
large report can't slow down the server. If a report hits a limit, the page
says so; narrow the time range or the filter, or group by fewer dimensions.

## API

The page uses these endpoints, which any signed-in user can call:

| Method and path | Purpose |
|---|---|
| `GET /api/filter/fields` | The field catalog |
| `POST /api/filter/parse` `{text}` | Check filter text: JSON form, canonical text, chips, and problems |
| `POST /api/filter/render` `{ast}` | Canonical text and chips for a filter's JSON form |
| `GET /api/filter/values?field=&op=&q=` | Value suggestions for a field |
| `POST /api/filter/complete` `{text, cursor}` | Text-mode completions at a cursor position |
| `POST /api/explore/query` | Run a report |
| `GET /api/export/summary` | The report's table as CSV |
| `GET /api/export/flows` | The matching flow records as CSV |
| `GET /api/saved-views` | Your own views and every shared view |
| `POST /api/saved-views` `{name, shared, state}` | Save a view |
| `GET /api/saved-views/{id}` | One view |
| `PATCH /api/saved-views/{id}` `{name, shared, state}` | Rename, save over, share, or stop sharing; omitted fields are unchanged |
| `DELETE /api/saved-views/{id}` | Delete a view |

A report request names a time range (`range`, such as `"1h"`, or `from` and
`to` in RFC 3339), a filter (`ast`, its JSON form, or `filter`, its text),
`group_by`, `metric` (`bps`, `bytes`, `packets`, or `flows`), `limit`, and
`include_ignored`. The response has the bucket times, each top group's
totals and time series with friendly names and ready-made filter text, Other,
the total, notices, and `resolution`: `raw` for flow records or `hourly` for
hourly totals. Filters are compiled to SQL only on the server.

The export endpoints take the same settings as URL query parameters:
`range` or `from` and `to`, `filter` (the filter text), `group_by`
(comma-separated or repeated), `metric`, `limit`, and `include_ignored`
(`1` or `true`); the raw export ignores grouping, metric, and top N. The
file name is in the `Content-Disposition` header, such as
`flowalyzer-top-remote.as-2026-11-30T1100Z-2026-11-30T1200Z.csv`. A raw
export sends the row limit in the `X-Flowalyzer-Row-Cap` header. Whether it
was cut short is known only at the end, so it comes as HTTP trailers:
`X-Flowalyzer-Rows` (the number of records sent) and `X-Flowalyzer-Capped`
(`true` if more records matched). The file itself has no marker line, so it
stays valid CSV. A request that is invalid, or a query that fails before any
data is sent, gets a JSON error as for reports; if the query fails partway,
the connection is closed so the download fails instead of looking complete.
A `HEAD` request checks an export request, and the session, without running
it; the page does this before each download, so an error is shown on the
page rather than saved as the file.

A saved view's `state` is a JSON object with a `version` (currently `1`)
and `search`, the page's URL parameters by name, such as
`{"version": 1, "search": {"f": "service = https", "r": "7d", "n": 20}}`.
Each parameter value is a string, a number, a boolean, or a list of those.
The server checks only this shape and the 16 KB limit and stores the state
as JSON without interpreting it (it may come back with its keys in another
order); it never runs the filter in it. The version lets a later release
convert views saved in an older layout. Each view in a response also has
`owner_id` (`null` once the owner's account is deleted), `owner_name`,
`mine` (your own view), and `can_edit` (you may change or delete it).
Changing or deleting a view you can see but not change returns 403; a view
you can't see returns 404.
