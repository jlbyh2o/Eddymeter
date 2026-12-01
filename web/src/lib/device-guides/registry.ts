import type { Device } from "../devices";
import type { ExporterSetup } from "../exporter-setup";
import { docsPageUrl, repoUrl } from "../links";
import type { DetectedVendor } from "../snmp";
import * as guides from "./guides";
import type { DeviceGroup, DeviceGuide, Verification } from "./types";

export type * from "./types";

/** The picker's groups, in order. */
export const deviceGroups: { value: DeviceGroup; label: string }[] = [
  { value: "router", label: "Routers and firewalls" },
  { value: "switch", label: "Switches" },
  { value: "generic", label: "Generic" },
];

function groupRank(group: DeviceGroup): number {
  return deviceGroups.findIndex((g) => g.value === group);
}

/** Every guide, by group and then by label. */
export const deviceGuides: DeviceGuide[] = Object.values(guides).sort(
  (a, b) => groupRank(a.group) - groupRank(b.group) || a.label.localeCompare(b.label),
);

/** The guides of each group that has any, in the picker's order. */
export function groupedGuides(
  list: DeviceGuide[] = deviceGuides,
): { value: DeviceGroup; label: string; guides: DeviceGuide[] }[] {
  return deviceGroups
    .map((g) => ({ ...g, guides: list.filter((guide) => guide.group === g.value) }))
    .filter((g) => g.guides.length > 0);
}

/** Returns the guide with the given ID. */
export function findGuide(id: string): DeviceGuide | undefined {
  return deviceGuides.find((g) => g.id === id);
}

/** Returns the guide whose vendor hint matches, ignoring case, if any. */
export function guideForVendorHint(hint: string): DeviceGuide | undefined {
  const h = hint.trim().toLowerCase();
  return h === "" ? undefined : deviceGuides.find((g) => g.vendorHint?.toLowerCase() === h);
}

/**
 * The guide for a device: the one for its vendor hint, or else the generic
 * guide for the protocol it exports.
 */
export function guideForDevice(device: Pick<Device, "vendor_hint" | "protocol">): DeviceGuide {
  const guide = guideForVendorHint(device.vendor_hint);
  if (guide) {
    return guide;
  }
  return device.protocol.toLowerCase().startsWith("sflow") ? guides.sflow : guides.netflow;
}

/**
 * The device-type guide that a device's vendor, detected over SNMP, points
 * to, if any.
 */
export function guideForDetected(
  detected: Pick<DetectedVendor, "guide"> | null | undefined,
): DeviceGuide | undefined {
  const guide = detected?.guide ? findGuide(detected.guide) : undefined;
  return guide?.vendorHint ? guide : undefined;
}

/**
 * Reports whether to suggest setting a device's type to the guide its
 * detected vendor points to: only while the device has no type. A device
 * whose type is set keeps it, even if SNMP says otherwise.
 */
export function suggestsDetectedType(
  guide: DeviceGuide | undefined,
  device: Pick<Device, "vendor_hint">,
): boolean {
  return guide !== undefined && device.vendor_hint.trim() === "";
}

function sflowOnly(guide: DeviceGuide): boolean {
  return guide.protocols.every((p) => p.startsWith("sFlow"));
}

/**
 * Reports whether a device should be switched to derive direction from
 * addresses: its guide says so and it still uses interface roles.
 */
export function suggestsAddresses(
  guide: DeviceGuide | undefined,
  device: Pick<Device, "direction_from">,
): boolean {
  return guide?.directionFrom === "addresses" && device.direction_from !== "addresses";
}

/**
 * The port to suggest for a guide: the device's default port if Eddymeter
 * listens on it, and otherwise one meant for the guide's protocols.
 */
export function suggestedPort(guide: DeviceGuide, server: ExporterSetup): number {
  const sflow = sflowOnly(guide);
  const { ports, sflow_ports: sflowPorts } = server;
  if (ports.includes(guide.defaultPort) && (sflow || !sflowPorts.includes(guide.defaultPort))) {
    return guide.defaultPort;
  }
  const sflowPort = sflowPorts[0];
  if (sflow && sflowPort !== undefined) {
    return sflowPort;
  }
  return server.suggested_port;
}

/**
 * Reports whether s is an IPv4 or IPv6 address. Script guides check
 * addresses on the server; steps guides use this.
 */
export function isIPAddress(s: string): boolean {
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(s)) {
    return s.split(".").every((n) => Number(n) <= 255);
  }
  if (!s.includes(":") || /[^0-9a-fA-F:.]/.test(s)) {
    return false;
  }
  try {
    return new URL(`http://[${s}]/`).hostname !== "";
  } catch {
    return false;
  }
}

/** Replaces {address} and {port} in a step. */
export function fillPlaceholders(text: string, values: { address: string; port: number }): string {
  return text
    .replaceAll("{address}", values.address || "<Eddymeter's address>")
    .replaceAll("{port}", values.port > 0 ? String(values.port) : "<port>");
}

/** The badge text of a verification status. */
export function verificationLabel(v: Verification): string {
  switch (v.status) {
    case "hardware":
      return `Tested on hardware (${v.versions})`;
    case "vm":
      return `Tested in a virtual machine (${v.versions})`;
    case "vendor-docs":
      return `Based on vendor documentation for ${v.versions}, untested`;
  }
}

/** The URL of a guide's page on the documentation site. */
export function guideDocsUrl(guide: DeviceGuide): string {
  return docsPageUrl(guide.docs);
}

/** The URL of a new "Device guide problem" issue about a guide, with the guide filled in. */
export function problemReportUrl(guide: DeviceGuide): string {
  const params = new URLSearchParams({
    template: "device-guide-problem.yml",
    title: `${guide.label}: `,
    guide: guide.label,
  });
  return `${repoUrl}/issues/new?${params}`;
}
