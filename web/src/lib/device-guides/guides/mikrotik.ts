import type { ScriptGuide } from "../types";

/** MikroTik RouterOS v7: Traffic Flow (IPFIX), with commands from internal/setuphelp/mikrotik.go. */
export const mikrotik: ScriptGuide = {
  id: "mikrotik",
  label: "MikroTik RouterOS",
  group: "router",
  vendorHint: "MikroTik",
  protocols: ["IPFIX"],
  defaultPort: 2055,
  summary: "Commands that send the router's Traffic Flow (IPFIX) to Eddymeter. Needs RouterOS 7.",
  kind: "script",
  script: "mikrotik",
  terminal: "the router's terminal (WinBox, WebFig, or SSH)",
  check:
    "Traffic Flow should show enabled=yes, and the target list this server's address and port.",
  undo: "Stops sending flows to this server. Traffic Flow is turned off only if no other targets remain; the timeouts stay as they are.",
  notes: [
    "`active-flow-timeout=1m` reports long connections every minute. With RouterOS's default of 30 minutes, a large download shows up late and all at once.",
    "`inactive-flow-timeout=15s` reports a connection 15 seconds after it goes quiet (the RouterOS default).",
    "`interfaces=all` doesn't double-count: RouterOS reports each direction of a connection once, with both its input and output interfaces.",
    "The commands first remove any target that already points at this address on one of Eddymeter's ports, so pasting them twice or switching ports doesn't make the router send every flow twice. Targets for other collectors are left alone.",
    "Within a minute, the router shows up on the Devices page waiting for approval. Its flows are stored once an admin approves it.",
  ],
  snmp: [
    "Optional: once the router is approved, open it on the Devices page and fill in **SNMP**. Eddymeter then writes RouterOS commands that turn on read-only SNMP for this server's address only.",
  ],
  snmpScript: {
    setup:
      "Paste these into the router's terminal. Pasting them again replaces the community rather than adding another.",
    restrict:
      "RouterOS's default community (named public unless renamed) answers any address once SNMP is on, and may allow writes. Unless something else reads the router with it, limit it to the router itself and turn off writes.",
    undo: "Stops Eddymeter from reading the router. If nothing else uses SNMP, also run `/snmp set enabled=no`.",
  },
  docs: "exporters/mikrotik-routeros",
  verification: { status: "hardware", versions: "RouterOS 7" },
};
