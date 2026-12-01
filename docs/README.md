# Eddymeter

Eddymeter collects **NetFlow**, **IPFIX**, and **sFlow** data from your routers
and switches and turns it into clear, fast traffic reports—who is using your
network, what they're talking to, and how much bandwidth it takes.

![The Eddymeter dashboard: internet traffic over time, devices, top internal hosts, and top services](images/dashboard-light.webp#gh-light-mode-only)
![The Eddymeter dashboard: internet traffic over time, devices, top internal hosts, and top services](images/dashboard-dark.webp#gh-dark-mode-only)

## Get up and running in minutes

1. **[Install with Docker Compose](installation.md)** — download one
   `compose.yaml` file and run `docker compose up -d` on a Linux host.
2. **[Complete the setup wizard](setup-wizard.md)** — open
   `https://<server>:8443/` to create your admin account, set retention, and
   download AS/country names automatically.
3. **[Connect a router or switch](devices.md)** — export IPFIX, NetFlow, or
   sFlow to Eddymeter, approve the device, and confirm its WAN/LAN interfaces.

## Documentation guide

### Getting started

- [Installation](installation.md) — requirements, Docker Compose setup, ports, and volumes
- [Setup wizard](setup-wizard.md) — what happens on first run and how to restore a backup
- [Upgrading](upgrading.md) — updating to a new release

### Devices and exporters

- [Devices](devices.md) — approving exporters and reading device health
- [MikroTik RouterOS](exporters/mikrotik-routeros.md) — quick IPFIX and SNMP setup for RouterOS v7
- [OpenWrt](exporters/openwrt.md) — softflowd (IPFIX) and snmpd setup for OpenWrt 24.10 and 25.12
- [OPNsense](exporters/opnsense.md) — NetFlow v9 export and the Net-SNMP plugin, set up in the web GUI
- [pfSense](exporters/pfsense.md) — IPFIX export with the softflowd package, set up in the web GUI
- [TP-Link Omada](exporters/tp-link-omada.md) — sFlow v5 from Omada switches through the Omada Controller; gateways and access points export no flows
- [Ubiquiti EdgeRouter (EdgeOS)](exporters/ubiquiti-edgeos.md) — IPFIX and SNMP setup for EdgeOS 2.0 and 3.0
- [sFlow switches](exporters/sflow.md) — configuring sFlow v5 and picking a sampling rate
- [VyOS](exporters/vyos.md) — IPFIX and SNMP setup for the VyOS rolling release, with commands for 1.4 and 1.5
- [Interfaces and roles](interfaces.md) — naming interfaces and marking them WAN, LAN, or Ignore
- [SNMP polling](snmp.md) — automatically fetching interface names and speeds

### Using Eddymeter

- [Dashboard](dashboard.md) — internet traffic, top hosts, services, ASes, and countries at a glance
- [Explore](explore.md) — interactive charts, Sankey diagrams, filters, CSV exports, and saved views
- [Filter language](filter-language.md) — examples, operators, and field reference
- [Subnet labels](subnet-labels.md) — giving your internal networks friendly names

### Administration

- [Settings](settings.md) — organization, retention, storage estimates, ports, TLS, and reference data
- [Two-factor authentication](two-factor.md) — TOTP setup, recovery codes, and admin policies
- [Audit log](audit-log.md) — tracking sign-ins and configuration changes
- [Configuration backup](backup.md) — exporting and restoring your configuration
- [Troubleshooting](troubleshooting.md) — recovering from a locked-out admin account

### Reference

- [HTTP API](api.md) — JSON endpoints used by the web UI and scripts
- [Architecture](architecture.md) — how Eddymeter works under the hood
- [Adding a device guide](adding-a-device-guide.md) — contributing setup instructions for another router, firewall, or switch
