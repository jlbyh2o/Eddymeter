<p align="center">
  <img src="web/public/favicon.svg" alt="Eddymeter logo" width="64" height="64">
</p>

<h1 align="center">Eddymeter</h1>

<p align="center">
  <strong>Easy-to-use network flow analysis for business networks.</strong>
</p>

<p align="center">
  <a href="https://github.com/jlbyh2o/Eddymeter/releases"><img src="https://img.shields.io/github/v/release/jlbyh2o/Eddymeter?sort=semver" alt="Latest release"></a>
  <a href="https://jlbyh2o.github.io/Eddymeter/"><img src="https://img.shields.io/badge/docs-GitHub%20Pages-1d6fd6" alt="Documentation"></a>
  <a href="https://github.com/jlbyh2o/Eddymeter/actions/workflows/ci.yml"><img src="https://github.com/jlbyh2o/Eddymeter/actions/workflows/ci.yml/badge.svg?branch=master" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue.svg" alt="License: Apache 2.0"></a>
</p>

<p align="center">
  <a href="https://jlbyh2o.github.io/Eddymeter/">Documentation</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#screenshots">Screenshots</a> ·
  <a href="ROADMAP.md">Roadmap</a> ·
  <a href="CONTRIBUTING.md">Contributing</a>
</p>

---

Eddymeter collects **NetFlow**, **IPFIX**, and **sFlow** data from your routers and switches and turns it into clear, fast traffic reports. Go from `docker compose up -d` to useful answers in minutes—with a browser-based setup wizard, friendly names everywhere, and no config files to edit.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/dashboard-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="docs/images/dashboard-light.webp">
    <img alt="Eddymeter dashboard showing internet traffic over time, devices, top internal hosts, and top services" src="docs/images/dashboard-light.webp">
  </picture>
</p>

## Why Eddymeter?

Flow data answers everyday network questions:

- What is using all our bandwidth right now?
- Which devices talked to that address last Tuesday?
- How much traffic goes to cloud backup each night?

Most flow analyzers are complicated to deploy and hard to read. Eddymeter runs on one Linux server with Docker Compose, guides you through first-run setup in the browser, and displays readable names—like `AS13335 Cloudflare`, `ether1 – ISP Uplink`, `HTTPS`, and `Accounting`—instead of raw numbers and IP addresses.

## Features

- **Simple setup, managed in the UI:** Deploy with Docker Compose, complete the browser-based setup wizard, and configure everything from the web interface.
- **Friendly names everywhere:** Automatic AS, country, service, and protocol names, optional SNMP interface discovery, and custom subnet labels—all applied retroactively to historical traffic.
- **Accurate totals by design:** Interface roles (`WAN`, `LAN`, `Ignore`) classify traffic direction automatically and warn if traffic is being double-counted. For exporters that can't report usable interfaces, direction can come from internal and external addresses instead.
- **Guided device setup:** Pick your device type when adding a device and get step-by-step instructions or ready-to-paste commands with your server's address filled in. Eddymeter recognizes the vendor over SNMP and suggests the right guide.
- **Approachable filtering:** Build filters visually with autocomplete chips, or switch to the text filter language at any time.
- **Interactive charts & Sankey diagrams:** Time-series charts, top-talker tables, Sankey flow diagrams, saved views, and CSV exports (summary or raw flows).
- **Built-in authentication & security:** Local Admin and Viewer accounts, optional TOTP two-factor authentication, TLS certificate upload, encrypted configuration backups, and an audit log.
- **Works online or offline:** Internet access is optional; AS/country databases download automatically when available (DB-IP Lite out of the box, or MaxMind GeoLite, IPinfo Lite, and IP2Location LITE).

## Screenshots

<details open>
<summary><strong>Explore — filters, time-series charts, Sankey diagrams, and top talkers</strong></summary>
<br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/explore-dark.webp">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/explore-light.webp">
  <img alt="Eddymeter Explore page with traffic over time and table of totals" src="docs/images/explore-light.webp">
</picture>
</details>

<details>
<summary><strong>Device health — live flow rate, decode counters, and duplicate-counting checks</strong></summary>
<br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/device-dark.webp">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/device-light.webp">
  <img alt="Eddymeter device health page showing flow rate history and health checks" src="docs/images/device-light.webp">
</picture>
</details>

<details>
<summary><strong>Settings — retention, disk usage estimates, ports, TLS, and backups</strong></summary>
<br>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/settings-dark.webp">
  <source media="(prefers-color-scheme: light)" srcset="docs/images/settings-light.webp">
  <img alt="Eddymeter settings page" src="docs/images/settings-light.webp">
</picture>
</details>

## Supported flow sources

| Protocol | Default UDP port | Status |
|---|---|---|
| **IPFIX** | `4739` / `2055` | Supported |
| **NetFlow v9** | `2055` | Supported |
| **NetFlow v5** | `2055` | Supported |
| **sFlow v5** | `6343` | Supported |

Every listening port auto-detects the protocol per packet. Eddymeter works with any router, firewall, or switch that exports these standards, and includes setup guides for common devices. Each guide says whether it was tested on hardware, in a virtual machine, or written from vendor documentation; [report a problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml) if one doesn't work for you.

- Setup guides: [MikroTik RouterOS](docs/exporters/mikrotik-routeros.md) · [OPNsense](docs/exporters/opnsense.md) · [pfSense](docs/exporters/pfsense.md) · [OpenWrt](docs/exporters/openwrt.md) · [VyOS](docs/exporters/vyos.md) · [Ubiquiti EdgeRouter](docs/exporters/ubiquiti-edgeos.md) · [TP-Link Omada switches](docs/exporters/tp-link-omada.md) · [sFlow switches](docs/exporters/sflow.md)
- Want a guide for another device? Vote for it among the [`needs votes` issues](https://github.com/jlbyh2o/Eddymeter/issues?q=is%3Aissue+is%3Aopen+label%3A%22needs+votes%22), or [add one](docs/adding-a-device-guide.md).

## Quick start

### Requirements

- x86_64 Linux server with [Docker Engine](https://docs.docker.com/engine/install/) and the Docker Compose plugin
- 4 GB RAM minimum (8 GB recommended)
- Disk space sized to your traffic and retention (Settings estimates usage once flows arrive)

### Install

1. Download `compose.yaml` from the [latest release](https://github.com/jlbyh2o/Eddymeter/releases) and start Eddymeter:

   ```sh
   VERSION=0.1.1  # check the Releases page for the latest version
   mkdir eddymeter && cd eddymeter
   curl -fsSLO "https://raw.githubusercontent.com/jlbyh2o/Eddymeter/v$VERSION/deploy/compose.yaml"
   echo "EDDYMETER_VERSION=$VERSION" > .env
   docker compose up -d
   ```

2. Open **`https://<server>:8443/`** in your browser and accept the initial self-signed certificate.
3. Follow the [setup wizard](docs/setup-wizard.md) to create your admin account, configure retention and reference data, and point your first router or switch at Eddymeter.

Make sure your firewall allows **TCP `8443`** (HTTPS UI) and **UDP `2055`, `4739`, `6343`** (flow export) from your network. See [Installation](docs/installation.md) for custom ports and volume details, and [Upgrading](docs/upgrading.md) for updating to a new release.

## Documentation

Full searchable documentation is available at **[jlbyh2o.github.io/Eddymeter](https://jlbyh2o.github.io/Eddymeter/)**, or directly in the [`docs/`](docs/README.md) folder:

- **Getting started:** [Installation](docs/installation.md) · [Setup wizard](docs/setup-wizard.md) · [Upgrading](docs/upgrading.md)
- **Devices:** [Devices](docs/devices.md) · [Setup guides](docs/README.md#devices-and-exporters) · [Interfaces & roles](docs/interfaces.md) · [SNMP polling](docs/snmp.md)
- **Using Eddymeter:** [Dashboard](docs/dashboard.md) · [Explore](docs/explore.md) · [Filter language](docs/filter-language.md) · [Subnet labels](docs/subnet-labels.md)
- **Administration:** [Settings](docs/settings.md) · [Two-factor auth](docs/two-factor.md) · [Configuration backup](docs/backup.md) · [Troubleshooting](docs/troubleshooting.md)

## Contributing

Contributions are welcome! Please read [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request. All commits require a DCO sign-off (`git commit -s`), and participants are expected to follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## License

Eddymeter is licensed under the [Apache License 2.0](LICENSE).
