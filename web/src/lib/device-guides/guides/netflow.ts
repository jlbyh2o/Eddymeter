import type { StepsGuide } from "../types";

/** Any router or firewall that exports IPFIX or NetFlow, for devices without a guide of their own. */
export const netflow: StepsGuide = {
  id: "netflow",
  label: "Other device (NetFlow or IPFIX)",
  group: "generic",
  protocols: ["IPFIX", "NetFlow v9", "NetFlow v5"],
  defaultPort: 2055,
  summary:
    "General settings for a router or firewall that exports IPFIX or NetFlow and has no guide of its own.",
  kind: "steps",
  setup: [
    "In the device's flow export (NetFlow, IPFIX, or J-Flow) settings, add a collector with address **{address}** and UDP port **{port}**.",
    "Choose **IPFIX** if the device offers it, otherwise **NetFlow v9**, or NetFlow v5 as a last resort. IPFIX and v9 carry IPv6 and NAT details that v5 lacks.",
    "Set the active flow timeout to about **1 minute**, so long connections are reported promptly, and the inactive timeout to about **15 seconds**.",
    "Export from the routed interfaces. If the device asks for a direction per interface, choose **ingress** only, so traffic isn't counted twice.",
    "Point the device at one address and port only; sending the same flows twice doubles the totals.",
  ],
  check: [
    "The device appears under **Waiting for approval** on the Devices page within a minute or two of its first export.",
    "If it doesn't, check that a firewall between the device and this server allows UDP port {port}.",
  ],
  undo: ["Remove the collector {address} port {port} from the device's flow export settings."],
  snmp: [
    "Optional: turn on read-only SNMP (v2c or v3) on the device, for {address} only. Then enter the same settings under **SNMP** on the device's page in Eddymeter, so it can read interface names and speeds.",
  ],
  docs: "devices",
};
