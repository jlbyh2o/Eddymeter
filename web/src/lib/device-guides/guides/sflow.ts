import type { StepsGuide } from "../types";

/** Any switch (or router) that exports sFlow v5, for devices without a guide of their own. */
export const sflow: StepsGuide = {
  id: "sflow",
  label: "Other device (sFlow)",
  group: "generic",
  protocols: ["sFlow v5"],
  defaultPort: 6343,
  summary: "General settings for a switch, or a router, that exports sFlow v5.",
  kind: "steps",
  setup: [
    "In the device's sFlow settings, add a collector (receiver) with address **{address}** and UDP port **{port}**.",
    "Set the agent address to the device's management address.",
    "Sample **ingress** traffic on the ports you want to see: about 1 in 1,000 packets on 1 Gb/s ports and 1 in 10,000 on 10 Gb/s ports, or more often on quiet networks, such as 1 in 256. Eddymeter scales the samples by the sampling rate.",
    "Set the counter polling interval to 30 seconds, or turn it off. Leave the header and datagram sizes at their defaults.",
    "If the device asks for a receiver timeout, set it to unlimited, or the device stops sending when it expires.",
  ],
  check: [
    "The device appears under **Waiting for approval** on the Devices page as an sFlow device once its first samples arrive.",
    "Some devices need both a receiver and a sampler on each port before they send anything.",
  ],
  undo: ["Remove the sFlow receiver {address} port {port}, or turn off sampling on the ports."],
  snmp: [
    "Optional: turn on read-only SNMP (v2c or v3) on the device, for {address} only. Then enter the same settings under **SNMP** on the device's page in Eddymeter, so it can read interface names and speeds.",
  ],
  docs: "exporters/sflow",
};
