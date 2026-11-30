# Explore

The Explore page answers "who is using the network, and for what?" It is the
page you land on after signing in. It shows traffic over time and a table of
the top talkers for a time range, a filter, and the dimensions you group by.

Everything on the page is in the URL, so you can bookmark a view or paste a
link into a ticket or chat.

## Time range

Pick a preset (last 15 minutes, hour, 24 hours, 7 days, or 30 days) or a
custom range. Presets refresh every minute. Drag across the chart to zoom in
on part of it; **Back to …** returns to the preset.

Times are shown in the organization's time zone (see
[Settings](settings.md)), or in your browser's time zone if none is set. A
custom range is entered in that time zone too.

Reports read individual flow records, which are kept for the flow retention
period (30 days by default). A range that starts earlier is shortened to the
retention period, with a notice.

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

A report request names a time range (`range`, such as `"1h"`, or `from` and
`to` in RFC 3339), a filter (`ast`, its JSON form, or `filter`, its text),
`group_by`, `metric` (`bps`, `bytes`, `packets`, or `flows`), `limit`, and
`include_ignored`. The response has the bucket times, each top group's
totals and time series with friendly names and ready-made filter text, Other,
the total, and notices. Filters are compiled to SQL only on the server.
