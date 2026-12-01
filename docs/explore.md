# Explore

The **Explore** page answers *"who is using the network, and for what?"* Open
it directly from the sidebar or by clicking any item on the
[dashboard](dashboard.md).

![Explore: traffic over time grouped by direction, with a table of totals](images/explore-light.webp#gh-light-mode-only)
![Explore: traffic over time grouped by direction, with a table of totals](images/explore-dark.webp#gh-dark-mode-only)

Everything on the page is encoded in the URL, so you can bookmark a report or
paste the link into a ticket or chat.

## Time range and resolution

Pick a preset (**15m**, **1h**, **6h**, **24h**, **7d**, **30d**) or a custom
range in your organization's time zone. Presets refresh every minute. Drag
across the chart to zoom into a narrower window.

### Resolution

Eddymeter automatically picks the fastest data source for your time range:

- **Flow records** (30 days by default) are used for ranges up to **48 hours**
  with fine chart buckets (down to 1 minute).
- **Hourly totals** (365 days by default) are used for ranges over **48 hours**
  or older than your raw flow retention. The chart shows **Hourly data** next
  to the time range, with totals matching raw records over the same hours.

A few per-packet fields—client/post-NAT ports (`src.port`, `dst.port`, `port`,
`nat.*.port`), `tcp.flags`, MAC addresses, and per-record `bytes`/`packets`—are
only stored in raw flow records. Filtering or grouping by those always uses raw
records (and trims older ranges with a notice).

## Filtering

The filter bar works in two interchangeable modes—switching between them never
changes what your filter matches:

- **Visual chips:** Click **Add filter**, pick a field and operator, and choose
  values with friendly-name autocomplete (AS names, countries, services,
  devices, interfaces, and subnet labels). Click a chip to edit it, **or** to
  add an alternative, or **×** to remove it.
- **Text mode:** Click **Text** to type expressions like
  `direction = outbound and remote.as = "Cloudflare"`, complete with
  autocomplete (`Tab` to accept, `Enter` to apply) and inline error fixes.

The direction buttons above the chart (**All**, **Internet**, **Outbound**,
**Inbound**, **Internal**, **Router**) are quick shortcuts for filtering by
`direction`. See [Filter language](filter-language.md) for examples and every
supported field.

## Grouping, charts, and tables

- **Group by** up to four dimensions (internal host, remote AS, service,
  country, device, interface, subnet, direction, and more).
- **Metric:** bits per second, bytes, packets, or flow records.
- **Top N:** show the top 10 (or more) groups; everything else rolls into
  **Other**.
- **Chart types:** switch between **Stacked**, **Lines**, and **Sankey**
  (which visualizes how traffic flows across 2–3 grouped dimensions, such as
  internal host → service → remote AS).
- **Click to filter:** click any value in the table—or a node/band in the
  Sankey diagram—to filter by it. **Alt-click** a table value to exclude it.

By default, records on interfaces marked **Ignore** are excluded; check
**Include ignored interfaces** when troubleshooting.

## Export

Open the **Export** menu to download a UTF-8 CSV matching the report on screen
(available to both admins and viewers):

- **Summary (CSV):** the grouped table (raw values plus friendly names, metric,
  percent share, bytes, packets, and flows), followed by **Other** and
  **Total**.
- **Raw flows (CSV):** individual matching flow records, streamed oldest first
  up to the row limit configured in [Settings](settings.md#export) (1,000,000
  rows by default). If more records match than the limit, narrow your filter or
  time range.

## Saved views

Use the **Views** menu next to the time range to save and reuse reports:

- **Personal views** are visible only to you.
- **Shared views** are visible to everyone on the server.
- Relative ranges (like **Last 7 days**) stay relative when reopened; custom
  and zoomed ranges stay fixed.
- A dot (`•`) next to the view name indicates unsaved changes. Use **Save**,
  **Save as new view…**, **Rename…**, **Share with everyone**, or **Delete…**
  from the menu.

| Role | Own views | Others' shared views | Others' personal views |
|---|---|---|---|
| **Viewer** | Full control | Open or save a copy | Hidden |
| **Admin** | Full control | Open, rename, update, or delete (cannot unshare) | Hidden |

For programmatic report queries, exports, and saved views, see
[HTTP API](api.md#explore-filters-exports-and-saved-views).
