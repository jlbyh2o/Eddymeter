# Roadmap

This roadmap shows what Eddymeter includes today and what is planned next. See
[docs/architecture.md](docs/architecture.md) for how Eddymeter works under the
hood.

## Shipped

### Foundation

- [x] License, contribution guide, and DCO sign-off checks
- [x] Go and React project architecture
- [x] CI: build, lint, tests, dependency license checks, automated dependency updates
- [x] Docker image and Docker Compose deployment
- [x] Automatic database migrations for PostgreSQL and ClickHouse

### Core collection & analysis

- [x] NetFlow v5, NetFlow v9, IPFIX, and sFlow v5 collection
- [x] Automatic discovery of new exporters with admin approval
- [x] Built-in setup helper with ready-to-paste MikroTik RouterOS v7 commands
- [x] Friendly names for devices, interfaces, subnet labels, ASes, countries, services, and protocols
- [x] Interface roles (WAN, LAN, ignore) and automatic traffic direction
- [x] Local accounts with Admin and Viewer roles
- [x] First-run setup wizard
- [x] Home dashboard
- [x] Explore page with visual filter builder, text filter language, charts, Sankey diagram, and shareable URLs
- [x] Personal and shared saved views
- [x] Hourly rollups for long time ranges
- [x] CSV export of summarized results and raw flow records

### Operations & security

- [x] Optional SNMP polling for interface names, descriptions, and speeds
- [x] TOTP two-factor authentication
- [x] TLS certificate upload
- [x] "Update available" notice
- [x] Dark mode (system-aware or per-user)
- [x] Configuration backup and restore during setup
- [x] Device health details (decode errors, duplicate-reporting checks)
- [x] Disk usage estimates and retention guidance
- [x] Optional DB-IP Lite, MaxMind GeoLite, IPinfo Lite, and IP2Location LITE reference data sources
- [x] Audit log viewer
- [x] Searchable user documentation site

### Device guides

- [x] Device-type picker with setup guides and a verification status for each
- [x] Guides for MikroTik RouterOS, OPNsense, pfSense, OpenWrt, VyOS, Ubiquiti EdgeRouter, and TP-Link Omada switches
- [x] Traffic direction from addresses for exporters without usable interfaces
- [x] Vendor detection over SNMP that suggests the matching guide
- [x] Device health hint for public LAN prefixes (such as delegated IPv6) in address mode

## In progress

- [ ] More device guides, prioritized by votes on the [`needs votes` issues](https://github.com/jlbyh2o/Eddymeter/issues?q=is%3Aissue+is%3Aopen+label%3A%22needs+votes%22)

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
