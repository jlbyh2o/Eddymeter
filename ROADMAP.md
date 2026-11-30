# Roadmap

Flowalyzer is in early development. This roadmap shows the planned order of
work, not dates, and it may change. See [docs/architecture.md](docs/architecture.md)
for the design.

## Milestone 0: Foundation

- License, contribution guide, and DCO sign-off checks
- Go and React project scaffold
- CI: build, lint, tests, dependency license checks, automated dependency updates
- Docker image and Docker Compose setup
- Database migration framework for PostgreSQL and ClickHouse

## Milestone 1: First usable release

- **Collection and devices:**
  - NetFlow v5, v9, and IPFIX collection
  - Automatic discovery of new exporters, with admin approval
  - Setup helper with ready-to-paste MikroTik RouterOS v7 configuration
- **Friendly names:**
  - devices, interfaces, and subnet labels
  - AS names, countries, services, and protocols
- **Counting once:**
  - Interface roles (WAN, LAN, ignore)
  - Traffic direction
  - Counting each conversation once
- **Accounts and setup:**
  - Local accounts with Admin and Viewer roles
  - First-run setup wizard
- **Explore page:**
  - Visual filter builder and text filter language
  - Traffic-over-time chart and Top-N table
  - Shareable URLs
- **Export:** CSV of summarized results and of raw flow records

## Milestone 2: Everyday use

- Home dashboard
- Saved views, personal and shared
- Sankey diagram of who talks to whom
- Hourly rollups for long time ranges
- sFlow v5 collection
- Optional SNMP polling for interface names
- TOTP two-factor authentication
- TLS certificate upload
- "Update available" notice
- Dark mode, following the system setting or chosen by each user
- Layout that uses the full width of large screens

## Milestone 3: Polish and operations

- Configuration backup, and restore during setup
- Device health details (decode errors, duplicate-reporting hints)
- Disk usage estimates and retention guidance
- Optional MaxMind GeoLite2 and IPinfo data sources
- Audit log viewer
- User documentation
- Setup guidance for more vendors

## Ideas for later

- Custom dashboards
- Reverse DNS host names
- MAC address vendor names
- VLAN names
- Let's Encrypt certificates via DNS validation
- Reference data upload for offline installs
- ARM builds

## Not planned

- Alerting
- Email, including scheduled reports
- Multi-tenancy (one install serves one organization)
- ISP or carrier-scale deployments
