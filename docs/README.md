# Flowalyzer documentation

Flowalyzer collects NetFlow, IPFIX, and sFlow data from your routers and
switches and turns it into clear, fast reports: who is using your network,
what they're talking to, and how much bandwidth it takes.

These pages are also published at
<https://jlbyh2o.github.io/Flowalyzer/>, with search.

## Getting started

- [Installation](installation.md): requirements, Docker Compose, and ports
- [Setup wizard](setup-wizard.md): the first-run setup, step by step
- [Upgrading](upgrading.md): moving to a new release

## Devices

- [Devices](devices.md): approving exporters and checking their health
- [MikroTik RouterOS](exporters/mikrotik-routeros.md): exporting IPFIX from RouterOS v7
- [sFlow switches](exporters/sflow.md): exporting sFlow from switches
- [Interfaces and roles](interfaces.md): naming interfaces and marking them WAN or LAN
- [SNMP polling](snmp.md): reading interface names and speeds from devices

## Using Flowalyzer

- [Dashboard](dashboard.md): internet traffic, top hosts, services, ASes, and countries at a glance
- [Explore](explore.md): traffic over time, top talkers, filters, and saved views
- [Filter language](filter-language.md): fields, operators, and examples
- [Subnet labels](subnet-labels.md): naming your networks

## Administration

- [Settings](settings.md): retention, flow ports, time zone, and more
- [Two-factor authentication](two-factor.md): signing in with a code from your phone
- [Audit log](audit-log.md): who signed in and changed what, and when
- [Configuration backup](backup.md): moving Flowalyzer to a new server
- [Troubleshooting](troubleshooting.md): getting back in when you're locked out

## Reference

- [Architecture](architecture.md): how Flowalyzer works
