# TP-Link Omada

Of TP-Link's Omada devices, only the **switches** export flows: they send
**sFlow v5** samples. Omada **gateways** (routers) and **access points**
don't export NetFlow, IPFIX, or sFlow at all; see
[Gateways and access points](#gateways-and-access-points) for what to do
instead.

An Omada switch managed by an Omada Controller is set up through the
controller, which has no sFlow page: you enter the switch's own sFlow
commands in a **Device CLI** profile, and the controller sends them to the
switch. A switch that isn't managed by a controller is set up in its own web
UI, under **MAINTENANCE → sFlow**.

This guide is **based on TP-Link's documentation and untested**: nobody has
run it on an Omada switch yet. It covers **Omada Controller 6.0 to 6.3**
(Software, Hardware, and Cloud-Based Controller). If something doesn't work,
please
[report a device guide problem](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml)
with your switch model, firmware, and controller version.

## Which devices export flows

| Device | Flow export | Source |
|---|---|---|
| Omada access switches with model numbers SG3xxx (such as SG3428, SG3428X-M2, SG3428XMP) | sFlow v5 | [How to Configure sFlow on Omada Switches](https://support.omadanetworks.com/us/document/106189/) |
| Omada aggregation switches | sFlow v5 | same |
| Omada campus switches | sFlow v5 | same |
| S6500 and S7500 series Omada switches | sFlow v5 | same |
| JetStream T2600G-18TS v2+, T2600G-28TS v3+, T2600G-28MPS v3+, T2600G-28SQ v1+, T2600G-52TS v3+ (standalone) | sFlow v5 | [Configuring sFlow](https://www.tp-link.com/us/configuration-guides/configuring_sflow/) |
| Other Omada switches (SG2xxx smart switches, ES and Agile switches) | Not confirmed | TP-Link's sFlow documentation doesn't list them |
| Omada gateways (ER605, ER707-M2, ER7206, ER7406, ER8411, and others) | None | See [below](#gateways-and-access-points) |
| Omada access points (EAP series) | None | See [below](#gateways-and-access-points) |

If your switch's CLI has no `sflow` commands, or its web UI has no
**MAINTENANCE → sFlow** page, it doesn't support sFlow.

## Setup

The quickest way is Eddymeter's built-in guide: open
**Devices → Add a device** and choose **TP-Link Omada switch** (or, for a
switch that is already sending samples, set its device type on its
**SNMP & setup** tab) to see these steps with your server's address and port
filled in.

The values used here:

| Setting | Value | Why |
|---|---|---|
| **Agent address** | The switch's management IPv4 address | Required before sFlow can be turned on; the switch reports itself by it. |
| **Collector** | Slot `1` of 4, address `192.0.2.2`, UDP port `6343` | Your Eddymeter server's address and sFlow port. Use a free slot if slot 1 is taken. The address must be IPv4. |
| **Max datagram size** | `1400` bytes | The default, `300`, fits one sample per datagram. |
| **Timeout** | `0` | The default: the collector never expires. |
| **Ingress sampling rate** | `1024` on every port (`8192` on 10 Gb/s ports) | Samples 1 in 1,024 packets as they enter the switch. TP-Link switches accept `0` (off) or 1024 to 65535, so 1024 is the most detailed setting. |
| **Egress sampling rate** | `0` (the default, off) | Sampling egress as well would sample each packet twice. |
| **Max header size** | `128` bytes (the default) | Enough for the Ethernet, IP, and TCP or UDP headers. |

See [sFlow switches](sflow.md#choosing-a-sampling-rate) for how the sampling
rate trades accuracy against load.

### Controller-managed switches (Device CLI)

Device CLI profiles have been in the Omada Controller since 5.9, and
TP-Link lists sFlow among the switch features verified to work through them.
The menu paths here are those of 6.0 to 6.3; on 5.9 to 5.15, the profiles are
under **Settings → CLI Configuration → Device CLI**.

1. Open the site in the Omada Controller and go to
   **Network Config → General Settings → CLI Configuration → Device CLI**.
   On Controller 6.3, you can also open a switch from **Devices** and go to
   **Manage Device → Config → Device CLI**.
2. Click **Create New Device CLI Profile**, name it `eddymeter-sflow`, and
   enter these lines under **CLI**:

   ```text
   #
   sflow address %agent%
   sflow collector collector-ID 1 ip 192.0.2.2
   sflow collector collector-ID 1 port 6343
   sflow collector collector-ID 1 maxData 1400
   sflow collector collector-ID 1 timeout 0
   sflow enable
   interface range gigabitEthernet 1/0/1-24
   sflow sampler collector-ID 1
   sflow sampler ingRate 1024
   ```

   - `#` on a line of its own enters configuration mode; the controller
     ignores anything after it on the same line.
   - `%agent%` is a Device CLI variable. Set **agent** to each switch's
     management IPv4 address when you select the switches. (With one switch,
     you can write its address instead.)
   - Change the `interface range` line to the switch's ports. Port names
     depend on their speed: `gigabitEthernet`, `two-gigabitEthernet`,
     `ten-gigabitEthernet`, and so on, as in `show interface status`. For a
     switch with several kinds, repeat the `interface range` line and the
     two `sflow sampler` lines for each, such as
     `interface range ten-gigabitEthernet 1/0/25-28` with `ingRate 8192`.
   - On **campus switches and Pro L3 switches**, one sampling rate applies
     to every port. Put the rate in global configuration mode instead:

     ```text
     interface range gigabitEthernet 1/0/1-48
     sflow sampler collector-ID 1
     exit
     sflow sampler ingRate 1024
     ```

3. Click **Next** and select the switches. Select only switches with the
   same ports: on a switch without them, the `interface range` line fails,
   and the `sflow sampler` lines after it fail too. Make one profile for
   each port layout. Then click **Save**. The new profile is inactive.
4. Click **Apply**. The profile becomes active (and can no longer be edited)
   and is sent to the switches.
5. Click **View CLI Details**. **Devices → Application Result** shows the
   result of each command. If a command fails, the switch still runs the
   ones after it; see [Check](#check).

Within a minute, the switch appears on Eddymeter's **Devices** page under
**Waiting for approval**. Approve it, name it, and set its interface roles
(see [Interfaces and roles](../interfaces.md)).

Running the profile twice is safe: each command sets a value, so the switch
ends up with one collector in the slot either way.

### Standalone switches (web UI)

On a switch that isn't managed by a controller, in its web UI:

1. **MAINTENANCE → sFlow → sFlow Agent**: turn on **sFlow Agent**, set
   **Agent Address** to the switch's management address, and click
   **Apply**. The **sFlow Version** is always v5.
2. **MAINTENANCE → sFlow → sFlow Collector**: select **Collector 1** (or a
   free one), set **Collector IP** to `192.0.2.2`, **Collector Port** to
   `6343`, **Maximum Datagram Size** to `1400`, leave **Timeout** at `0`, and
   click **Apply**.
3. **MAINTENANCE → sFlow → sFlow Sampler**: select every port, set
   **Collector ID** to `1`, **Ingress Sampling Rate** to `1024`, and leave
   **Egress Sampling Rate** at `0` and **Maximum Header Size** at `128`.
   Click **Apply**. On campus and Pro L3 switches, the rates at the top of
   the page apply to every port; set them first, then select the ports and
   their collector.
4. Click **Save** to keep the settings after a restart.

The same commands as above work on the standalone switch's CLI (SSH or
console), after `configure`; finish with `copy running-config
startup-config`.

## Check

On the switch, from the controller's **Tools → Terminal** (on the switch's
page), or from the standalone switch's CLI:

```text
show sflow global
show sflow collector
show sflow sampler
```

- `show sflow global` shows **sFlow Status: Enable** and the agent address.
- `show sflow collector` lists `192.0.2.2`, port `6343`, in the slot you
  used, with **Timeout** `0`.
- `show sflow sampler` lists each port with that collector and an
  **IngRate** of `1024`.

In Eddymeter, the switch appears on the **Devices** page under **Waiting for
approval** within a minute. If it doesn't, check that UDP port 6343 is open
from the switch to the Eddymeter server.

## Undo

Create another Device CLI profile for the same switches with:

```text
#
interface range gigabitEthernet 1/0/1-24
sflow sampler collector-ID 0
exit
sflow collector collector-ID 1 ip 0.0.0.0
```

with the same `interface range` lines as the setup profile, each followed
by `sflow sampler collector-ID 0`, and the collector slot you used. Collector ID `0`
means the port sends its samples to no collector. TP-Link's CLI reference
has no command that deletes a collector, so the last line sets the slot's
address back to its default, `0.0.0.0`; if the switch rejects it, the slot
keeps Eddymeter's address but no port sends to it.

If nothing else on the switch uses sFlow, turn it off altogether and remove
the agent address by adding:

```text
no sflow enable
no sflow address %agent%
```

Apply the profile and check the results. Then delete both profiles.
Deleting a profile doesn't change the switch, but the controller sends every
active profile again when the switch is adopted again or its firmware is
upgraded, and that would turn sFlow back on.

On a standalone switch, set **Collector ID** to `0` for the ports on the
**sFlow Sampler** page, set the collector's **Collector IP** back to
`0.0.0.0` on the **sFlow Collector** page, turn off **sFlow Agent** if
nothing else uses it, and save.

## SNMP (optional)

Turning on read-only SNMP lets Eddymeter read the switch's port names,
descriptions, and speeds instead of you entering them by hand (see
[SNMP polling](../snmp.md)).

In controller mode, SNMP is set once for the whole site:

1. Go to **Network Config → General Settings → SNMP** (on Controller 5.x,
   **Settings → Services → SNMP**).
2. Turn on **SNMPv3** and enter a **Username**.
   - On Omada Controller **6.2.10 and later**, set **Security Level** to
     **AuthPriv**, **Authentication Mode** to **SHA**, **Privacy Mode** to
     **AES**, and enter an **Authentication Password** and a **Privacy
     Password**.
   - Before 6.2.10, SNMPv3 is always **AuthNoPriv** with MD5
     authentication and a single **Password**: requests are authenticated,
     but nothing is encrypted.
3. Leave **SNMPv1 & SNMPv2c** off. If you must use it, set the
   **Community String** to a long random string; it travels in clear text.
4. Click **Apply**. Every device in the site that supports SNMP takes these
   settings (on Controller 6.3, unless a device's own **SNMP** setting is
   **Custom**). Agile switches don't support the SNMPv3 settings.
5. In Eddymeter, open the switch on the **Devices** page, go to its
   **SNMP & setup** tab, and enter: **SNMPv3**, the username, security level
   **authPriv**, authentication **SHA (SHA-1)** with the authentication
   password, and privacy **AES (128-bit)** with the privacy password. (On an
   older controller: **authNoPriv** and **MD5 (obsolete)**.)

SNMP access to controller-managed devices is read-only. The controller has
no setting that limits SNMP to one address, so the username and password are
the only protection: keep the switches' management addresses reachable only
from trusted networks. (Omada switches' **Access Control** feature limits
*every* way of managing the switch, not just SNMP, to listed addresses; it
isn't needed for Eddymeter, and a wrong entry can lock you out.)

A standalone switch has SNMP settings of its own in its web UI and CLI
(`snmp-server` commands); create a read-only SNMPv3 user there.

### Check SNMP

Click **Test** on the device's SNMP settings in Eddymeter. It should list the
switch's ports by name.

### Remove SNMP

Turn off **SNMPv3** (and **SNMPv1 & SNMPv2c**) under
**Network Config → General Settings → SNMP** and click **Apply**, unless
another system still uses it.

## Gateways and access points

No Omada gateway exports NetFlow, IPFIX, or sFlow, in standalone or
controller mode: TP-Link's gateway user guides (standalone and Omada
Controller 6.1 and 6.3), datasheets, and firmware release notes through
October 2026 mention none of them, and nothing in the Omada Controller
release notes through 6.3 adds them. Omada access points (EAP series) don't
export flows either.

To see a gateway's traffic in Eddymeter anyway:

- **Sample it on an Omada switch.** Set up sFlow, as above, on the switch
  the gateway's LAN port plugs into. Every packet between the LAN and the
  internet crosses that port, so the switch port facing the gateway shows
  the internet traffic. Give it the **WAN** role in Eddymeter (see
  [Interfaces and roles](../interfaces.md)), and the other ports **LAN**.
  The samples carry internal addresses, as the gateway's NAT sits on the far
  side of that port. Traffic that the gateway routes between your VLANs
  enters the switch twice, once from the sending host and again from the
  gateway, so it's sampled twice and counted twice: once from the host's
  port and once, as inbound traffic, from the gateway's port.
- **Mirror a port.** Omada gateways can mirror ports: in the controller,
  open the gateway's **Ports**, edit a free port, and turn on **Mirroring**
  with the LAN or WAN port as the mirrored port. Connect that port to a host
  that runs a flow exporter, such as a Linux server with an IPFIX probe, and
  send its flows to Eddymeter.

## Known quirks

- **IPv4 only.** The agent address and collector address must be IPv4
  addresses; TP-Link's CLI reference doesn't accept IPv6 for either.
- **No counter polling settings.** TP-Link's documentation has no counter
  polling interval. Eddymeter uses only the flow samples and ignores counter
  samples, so this doesn't matter.
- **Sampling rate.** The lowest sampling rate is 1 in 1,024 packets, so a
  host that sends only a few packets may not appear in a short time window.
  Totals for busy hosts and links are accurate. Eddymeter scales every
  sample by the rate the switch reports in it.
- **Two kinds of rate settings.** Access and aggregation switches set the
  rate per port; campus and Pro L3 switches set one rate for every port.
- **Four collectors.** A switch sends to at most four collectors, and each
  port sends its samples to only one of them. Pointing a port at Eddymeter
  takes it away from any other collector it was sending to.
- **Device CLI profiles are sent once.** The controller sends a profile when
  you apply it, again when you click **Apply Again** on
  **Devices → Application Result**, and again (with all other settings)
  when the switch is adopted or upgraded. TP-Link's documentation doesn't
  say whether the switch keeps the settings after a restart; after
  restarting a switch, run `show sflow global` and click **Apply Again** if
  sFlow is off.
- **Profiles can't be edited once applied.** To change a setting, apply a
  new profile with the new command, which replaces the old value, then
  delete the old profile.
- **Interface numbers.** TP-Link's documentation doesn't say how the port
  numbers in sFlow samples relate to SNMP interface indexes. If SNMP names
  don't line up with the ports in Eddymeter, please
  [report it](https://github.com/jlbyh2o/Eddymeter/issues/new?template=device-guide-problem.yml).
- **Overlapping switches.** If several switches export, traffic between
  them is sampled on each switch it enters. Give the ports that link the
  switches the **Ignore** role on all but one switch, as described in
  [sFlow switches](sflow.md#avoid-counting-traffic-twice).
- **Source address.** Eddymeter identifies the switch by the address its
  sFlow packets come from, normally its management address. If that isn't
  the agent address, approve the address shown on the Devices page.

## Sources

This guide is **based on vendor documentation for Omada Controller 6.0 to
6.3 and untested**. It follows:

- [How to Configure sFlow on Omada Switches](https://support.omadanetworks.com/us/document/106189/)
  (TP-Link FAQ, dated 08-19-2026): supported switch series, the web UI and
  CLI steps, sampling rate range, four collectors, sFlow version 5
- [Configuring sFlow](https://www.tp-link.com/us/configuration-guides/configuring_sflow/)
  (TP-Link configuration guide for the T2600G series): every web UI field,
  its range and default, and the `show sflow` output
- [CLI Reference Guide, JetStream Switches, REV5.0.0](https://static.tp-link.com/upload/manual/2023/202310/20231017/1910013256_TL-SG3428XMP_CLI.pdf)
  (September 2022), chapter 59, sFlow Commands: `sflow address`,
  `sflow enable`, `sflow collector`, `sflow sampler`, and `show sflow`
- [Manage Switches via the Omada Controller, REV6.3.0](https://static.tp-link.com/upload/manual/2026/202608/20260814/1900004466_Manage%20Switches%20via%20the%20Omada%20Controller_6.3.0.pdf)
  (Omada Controller 6.3): Device CLI profiles; the switch settings have no
  sFlow page
- [Omada Controller User Guide V6.0](https://support.omadanetworks.com/en/document/111217/):
  **Use CLI Configuration** (precautions, prohibited commands, how profiles
  are applied) and **Configure SNMP Settings**
- [CLI Configuration Guide for Omada SDN Controller (v5.9.9 and above)](https://support.omadanetworks.com/us/document/13121/)
  (TP-Link FAQ, dated 08-31-2026): CLI configuration supports Omada switches
  only; sFlow is among the modules verified to work; failed commands, undo,
  and re-application behavior
- [Omada SDN Controller User Guide V6.3](https://static.tp-link.com/upload/manual/2026/202608/20260818/1900004421_Omada%20SDN%20Controller_V6.3_User%20Guide.pdf)
  and [REV5.15.24](https://static.tp-link.com/upload/manual/2025/202506/20250630/1910013934_Omada%20SDN%20Controller_User%20Guide_REV5.15.24.pdf):
  the SNMP page, its fields, and read-only access for managed devices
- [How to Configure SNMP on Omada Controller](https://support.omadanetworks.com/en/document/119619/)
  (TP-Link FAQ for Controller 6.0 and later, dated 10-20-2026): SNMPv3
  security modes and the 6.2.10 change
- [Release Notes for Omada Software Controller v6.3.0](https://static.tp-link.com/upload/software/2026/202608/20260828/Omada%20Software%20Controller%20v6.3.0%20Release%20Note.pdf):
  site-level SNMP settings and the Device CLI menu path
- [Manage Gateways via the Omada Controller, 6.1.0](https://static.tp-link.com/upload/document-and-bulletins/2026/202602/20260228/1900002174_Manage%20Gateways%20via%20the%20Omada%20Controller_6.1.0.pdf)
  and [V6.3](https://static.tp-link.com/upload/manual/2026/202608/20260817/Manage%20Gateway%20via%20the%20Omada%20Controller(V6.3%EF%BC%89.pdf),
  [Manage APs via the Omada Controller (V6.3)](https://static.tp-link.com/upload/manual/2026/202608/20260814/1900004480_Manage%20APs%20via%20the%20Omada%20Controller%20(V6.3).pdf),
  the standalone [ER7206 v2](https://static.tp-link.com/upload/manual/2024/202404/20240412/ER7206(UN)2.0_UG.pdf)
  and [ER8411](https://static.tp-link.com/upload/manual/2023/202311/20231116/1910013557_ER8411(UN)_UG.pdf)
  user guides, the Omada gateway firmware release notes through October
  2026, and the [ER605 v2.30](https://static.tp-link.com/upload/product-overview/2026/202610/20261008/ER605(UN)2.30_Datasheet.pdf)
  and [ER8411 v1.61](https://static.tp-link.com/upload/product-overview/2026/202604/20260424/ER8411(UN)%20v1.61%20Data%20Sheet.pdf)
  datasheets: none mentions NetFlow, IPFIX, or sFlow; gateways offer port
  mirroring

No public, redistributable capture of an Omada switch's sFlow export was
found, so Eddymeter has no decode test fixture for it yet.
