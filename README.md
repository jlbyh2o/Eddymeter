# Flowalyzer

**Easy-to-use network flow analysis for business networks.**

[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

> [!NOTE]
> Flowalyzer is in early development and is not ready for use yet. Watch or
> star the repository to follow progress, and see the [roadmap](ROADMAP.md)
> for what's planned.

Flowalyzer collects NetFlow, IPFIX, and sFlow data from your routers and
switches and turns it into clear, fast reports. You can see who is using your
network, what they're talking to, and how much bandwidth it takes.

## Why Flowalyzer?

Flow data answers everyday questions:

- What is using all our bandwidth right now?
- Which devices talked to that address last Tuesday?
- How much traffic goes to cloud backup each night?

The tools that answer these questions are often hard to deploy and harder to
read. Flowalyzer is built around a simple goal: go from install to useful
answers in minutes, without config files and without memorizing port numbers
or AS numbers.

## Planned features

- **Simple setup:** run it with Docker Compose, then finish setup in a
  browser-based wizard. Everything after that is configured in the web
  interface.
- **Friendly names everywhere:** see "AS13335 Cloudflare", "ether1 – ISP
  Uplink", "HTTPS", or "Accounting" instead of bare numbers and addresses, and
  filter by those names too. Names you add later apply to historical data.
- **Accurate totals:** routers that report traffic on several interfaces are
  handled automatically, so each conversation is counted once.
- **Powerful, approachable filtering:** build filters visually with
  autocomplete, or type them in a simple filter language.
- **Charts and tables:** traffic over time, top talkers, top services and
  destinations, and who talks to whom.
- **CSV export:** summarized results or individual flow records.
- **Built-in authentication:** local accounts with Admin and Viewer roles, and
  optional two-factor authentication.
- **Works online or offline:** internet access is optional. Features that
  need it, like downloading AS and country data, say so when it's
  unavailable.

## Supported flow sources

| Protocol | Status |
|---|---|
| IPFIX | Planned, Milestone 1 |
| NetFlow v9 | Planned, Milestone 1 |
| NetFlow v5 | Planned, Milestone 1 |
| sFlow v5 | Supported, Milestone 2 |

Flowalyzer aims to work with any device that exports these standard
protocols. MikroTik RouterOS v7 is the first platform with a built-in setup
helper. Support for more vendors will be tested and documented over time.
Setup guides: [MikroTik RouterOS](docs/exporters/mikrotik-routeros.md) and
[sFlow switches](docs/exporters/sflow.md).

## Requirements (planned)

- x86_64 Linux host with Docker and Docker Compose
- 4 GB RAM minimum, 8 GB recommended
- Disk space sized to your traffic volume and retention period. Once flows
  are arriving, Settings estimates the space your retention needs and warns
  admins before the disk runs out (see [Storage](docs/settings.md#storage))

## Getting started

Installation instructions will be published with the first release.

After installing, open `https://<server>:8443/` in a browser. A
[first-run setup wizard](docs/setup-wizard.md) checks the server, creates
the admin account, sets the organization's name and time zone, the flow
ports and retention, downloads reference data, and waits for your first
router's flows so you can approve it and confirm its WAN and LAN
interfaces. It takes a few minutes, and everything can be changed later in
Settings.

## Upgrading

Flowalyzer never updates itself. Admins see a notice in the web UI when a
new release is out, with a link to its release notes (turn the check off
under **Settings → Updates**). To upgrade, run this in the directory with
Flowalyzer's `compose.yaml`:

```sh
docker compose pull && docker compose up -d
```

If your `.env` file pins a version with `FLOWALYZER_VERSION`, set it to the
new version first; without it, Compose uses the `latest` release.
Database schema changes are applied automatically when the new version
starts. Read the release notes first for anything that needs your
attention.

## Documentation

- [Setup wizard](docs/setup-wizard.md): the first-run setup, step by step
- [Architecture](docs/architecture.md): how Flowalyzer works
- [Audit log](docs/audit-log.md): who signed in and changed what, and when
- [Dashboard](docs/dashboard.md): internet traffic, top hosts, services, ASes, and countries at a glance
- [Devices](docs/devices.md): approving exporters and checking their health
- [Explore](docs/explore.md): traffic over time, top talkers, filters, and saved views
- [Filter language](docs/filter-language.md): fields, operators, and examples
- [Interfaces and roles](docs/interfaces.md): naming interfaces and marking them WAN or LAN
- [Settings](docs/settings.md): retention, flow ports, time zone, and more
- [Subnet labels](docs/subnet-labels.md): naming your networks
- [Two-factor authentication](docs/two-factor.md): signing in with a code from your phone
- [Troubleshooting](docs/troubleshooting.md): getting back in when you're locked out
- [Roadmap](ROADMAP.md): what's planned and in what order

## Contributing

Contributions are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md)
first. All commits require a DCO sign-off. Everyone participating in the
project is expected to follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## License

Flowalyzer is licensed under the [Apache License 2.0](LICENSE).
