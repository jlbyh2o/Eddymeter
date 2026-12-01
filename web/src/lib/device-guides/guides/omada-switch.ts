import type { StepsGuide } from "../types";

/**
 * TP-Link Omada switches: sFlow v5, set up with switch CLI commands that the
 * Omada Controller pushes as a Device CLI profile (the controller has no sFlow
 * page). Omada gateways and access points don't export flows, so there is no
 * guide for them.
 */
export const omadaSwitch: StepsGuide = {
  id: "omada-switch",
  label: "TP-Link Omada switch",
  group: "switch",
  vendorHint: "Omada",
  protocols: ["sFlow v5"],
  defaultPort: 6343,
  summary:
    "An Omada Controller Device CLI profile that sends a switch's sFlow v5 samples to Eddymeter. Written for Omada Controller 6.0 to 6.3 and Omada access, aggregation, and campus switches.",
  kind: "steps",
  setup: [
    "In the Omada Controller, open the site and go to **Network Config → General Settings → CLI Configuration → Device CLI**. Click **Create New Device CLI Profile** and name it `eddymeter-sflow`.",
    "Under **CLI**, enter the lines below, one per line. The collector address must be IPv4: if {address} is an IPv6 address, choose an IPv4 address under **Eddymeter address**.",
    "`#`",
    "`sflow address %agent%`",
    "`sflow collector collector-ID 1 ip {address}`",
    "`sflow collector collector-ID 1 port {port}`",
    "`sflow collector collector-ID 1 maxData 1400`",
    "`sflow collector collector-ID 1 timeout 0`",
    "`sflow enable`",
    "`interface range gigabitEthernet 1/0/1-24`",
    "`sflow sampler collector-ID 1`",
    "`sflow sampler ingRate 1024`",
    "Change the `interface range` line to the switch's ports, such as `two-gigabitEthernet 1/0/1-8` or `ten-gigabitEthernet 1/0/25-28`. For each other kind of port, add another `interface range` line followed by the two `sflow sampler` lines (`ingRate 8192` is enough on 10 Gb/s ports).",
    "Click **Next** and select the switches: only switches with the same ports, since the `interface range` lines fail on others. Set the variable **agent** to each switch's management IPv4 address, then click **Save**.",
    "Click **Apply** on the profile, then **View CLI Details**: every command should show as successful on **Devices → Application Result**.",
  ],
  notes: [
    "`#` enters configuration mode and must be on a line of its own. `sflow address` sets the address the switch reports itself as; `maxData 1400` lets each datagram carry several samples rather than one; `timeout 0` keeps the collector from expiring; `ingRate 1024` samples 1 in 1,024 packets arriving on each port.",
    "Collector `1` is one of four slots. If `show sflow collector` (under **Tools → Terminal** on the switch's page) lists another collector in slot 1, use a free slot from 1 to 4 in every line instead.",
    "Campus and Pro L3 switches set one sampling rate for every port: enter `exit` before the `sflow sampler ingRate 1024` line so it applies globally, and keep `sflow sampler collector-ID 1` under `interface range`.",
    "Sample ingress only (leave the egress rate at `0`), so each packet is sampled once as it enters the switch. If several switches export, give the ports that link them **Ignore** on all but one switch.",
    "A switch not managed by a controller is set up in its own web UI under **MAINTENANCE → sFlow** (**sFlow Agent**, **sFlow Collector**, **sFlow Sampler**), with the same values.",
    "Within a minute, the switch shows up on the Devices page waiting for approval. Its samples are stored once an admin approves it.",
  ],
  check: [
    "On the switch's page in the controller, open **Tools → Terminal** and run `show sflow global`: **sFlow Status** should be `Enable` and **Agent Address** the switch's address.",
    "`show sflow collector` lists {address} and port {port} in the slot you used, and `show sflow sampler` lists the ports with that collector and an **IngRate** of 1024.",
    "The switch appears under **Waiting for approval** on the Devices page. If it doesn't, check that UDP port {port} is open from the switch to {address}.",
  ],
  undo: [
    "Create another Device CLI profile for the same switches with `#`, the same `interface range` lines as before, each followed by `sflow sampler collector-ID 0`, then `exit` and `sflow collector collector-ID 1 ip 0.0.0.0` to clear the slot. Apply it.",
    "If no other collector uses sFlow on the switch, also add `no sflow enable` and then `no sflow address %agent%` to turn sFlow off altogether.",
    "Then delete both profiles: deleting a profile doesn't change the switch, but a profile that is left in place is applied again when the switch is adopted again or upgraded.",
  ],
  snmp: [
    "Optional: in the Omada Controller, go to **Network Config → General Settings → SNMP** and turn on **SNMPv3** with a **Username**. Every device in the site that supports SNMP uses these settings.",
    "On Omada Controller 6.2.10 and later, set **Security Level** to **AuthPriv**, **Authentication Mode** to **SHA**, and **Privacy Mode** to **AES**, with an **Authentication Password** and a **Privacy Password** of their own. Earlier controllers offer only **AuthNoPriv** with MD5 and a single **Password**.",
    "Leave **SNMPv1 & SNMPv2c** off, and click **Apply**. Access through the controller is read-only.",
    "The controller can't limit SNMP to one address, so keep the switches' management addresses reachable only from trusted networks.",
    "Once the switch is approved, enter the user on its **SNMP & setup** tab in Eddymeter: SNMPv3, **authPriv**, authentication **SHA (SHA-1)** with the authentication password, and privacy **AES (128-bit)** with the privacy password (on an older controller, **authNoPriv** and **MD5**).",
  ],
  docs: "exporters/tp-link-omada",
  verification: {
    status: "vendor-docs",
    versions: "Omada Controller 6.0 to 6.3",
  },
};
