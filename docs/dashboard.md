# Dashboard

The dashboard is the page you land on after signing in. It answers "what is
the network doing?" at a glance, for one time range:

- **Internet traffic:** inbound and outbound traffic over time, with each
  direction's total and average rate.
- **Devices:** inbound and outbound bytes for each device.
- **Top internal hosts**, **top services**, **top remote ASes**, and **top
  countries:** the ten largest of each, by bytes, with friendly names (such
  as `AS13335 Cloudflare` or `443 (HTTPS)`) and a bar showing each one's
  share of the total.

![The dashboard: traffic totals, internet traffic over time, devices, top internal hosts, and top services](images/dashboard-light.webp#gh-light-mode-only)
![The dashboard: traffic totals, internet traffic over time, devices, top internal hosts, and top services](images/dashboard-dark.webp#gh-dark-mode-only)

Every widget counts internet traffic only: the outbound and inbound
directions, as the **Internet** button on the Explore page does. Traffic
between internal networks and traffic to or from the router itself are left
out (see [Interfaces and roles](interfaces.md)).

## Time range and counting

Pick a time range: the last hour, 6 hours, 24 hours (the default), 7 days,
or 30 days. It applies to every widget, and the widgets refresh every
minute.

**Include ignored interfaces** counts records on interfaces marked
**ignore** too, as on the Explore page. Their direction is **ignored**, so
the traffic chart and the device totals show them as a third direction next
to inbound and outbound, and the top lists include them.

Both are kept in the URL, so you can bookmark the dashboard with a time range.

## Opening a widget in Explore

Each widget is an Explore report, so its names, totals, and choice of flow
records or hourly totals match the Explore page exactly (see
[Explore](explore.md#resolution)). From the dashboard:

- **Open in Explore** opens the widget's report with the same time range and
  counting setting.
- **Click an item** to open Explore filtered to it, grouped by something that
  breaks it down:

  | Item | Explore filter | Grouped by |
  |---|---|---|
  | A direction (traffic chart) | that direction | internal host |
  | Internal host | internet traffic of that host | service |
  | Service | internet traffic on that service | internal host |
  | Remote AS | internet traffic with that AS | internal host |
  | Country | internet traffic with that country | remote AS |
  | Device | internet traffic of that device | direction |
  | One direction of a device | that device and direction | internal host |

- **Click a line** in the traffic chart to open that direction, or **drag
  across the chart** to open Explore on part of the range.

## When there is nothing to show

Until a router sends flows and an admin approves it, the dashboard says no
flows have been recorded yet and links to the **Devices** page, where
**Add a device** shows how to point a router at Eddymeter: choose the device
type for its guide, with this server's address filled in. If devices are approved but
none sent flows in the time range, the dashboard says so; check the devices
or pick a longer range.

If some traffic is on interfaces without a role, its direction is unknown, so
it isn't counted as inbound or outbound. The dashboard then warns that
totals may be wrong and links to the devices whose interfaces need a role.

A widget whose report fails shows the error and a **Try again** button; the
other widgets are not affected.
