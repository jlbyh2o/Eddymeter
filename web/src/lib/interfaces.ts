import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

/** An interface role. Unassigned interfaces have a null role. */
export type InterfaceRole = "wan" | "lan" | "ignore";

/** Where a role came from: Flowalyzer's suggestion, or an admin. */
export type RoleSource = "suggested" | "manual";

/** A device interface, as returned by the interface API. */
export interface DeviceInterface {
  device_id: number;
  ifindex: number;
  /** The name an admin gave the interface, or "". */
  name: string;
  /** The name to show: the admin's name, else the SNMP name, else "". */
  display_name: string;
  /** Read over SNMP: ifName, ifAlias, and the speed in bits per second (0 if unknown). */
  snmp_name: string;
  snmp_description: string;
  snmp_speed: number;
  role: InterfaceRole | null;
  role_source: RoleSource | null;
  suggestion: { role: InterfaceRole; reason: string } | null;
  flows: number;
  bytes: number;
  /** Share of IPv4 bytes to or from public addresses; null without IPv4. */
  public_share: number | null;
  /** Share of the bytes on all of the device's interfaces. */
  traffic_share: number;
  /** Null for an interface found by SNMP that hasn't carried flows. */
  first_seen: string | null;
  last_seen: string | null;
  updated_at: string;
}

export const roleLabels: Record<InterfaceRole, string> = {
  wan: "WAN",
  lan: "LAN",
  ignore: "Ignore",
};

export const roleDescriptions: Record<InterfaceRole, string> = {
  wan: "Faces the internet or another outside network.",
  lan: "Faces an internal network.",
  ignore: "Its traffic is left out of totals.",
};

/** The server's maximum interface name length (internal/interfaces). */
export const MAX_INTERFACE_NAME_LENGTH = 64;

/** How often interface lists refresh; the server saves traffic every 30 seconds. */
export const INTERFACES_REFRESH_MS = 15_000;

export const interfacesQueryKey = ["interfaces"] as const;

export function deviceInterfacesQueryKey(deviceId: number) {
  return [...interfacesQueryKey, deviceId] as const;
}

export function deviceInterfacesQueryOptions(deviceId: number) {
  return queryOptions({
    queryKey: deviceInterfacesQueryKey(deviceId),
    queryFn: async ({ signal }) =>
      (
        await apiFetch<{ interfaces: DeviceInterface[] }>(`/api/devices/${deviceId}/interfaces`, {
          signal,
        })
      ).interfaces,
    refetchInterval: INTERFACES_REFRESH_MS,
  });
}

/** Every device's interfaces. */
export const allInterfacesQueryOptions = queryOptions({
  queryKey: [...interfacesQueryKey, "all"] as const,
  queryFn: async ({ signal }) =>
    (await apiFetch<{ interfaces: DeviceInterface[] }>("/api/interfaces", { signal })).interfaces,
  refetchInterval: INTERFACES_REFRESH_MS,
});

function interfacePath(deviceId: number, ifindex: number): string {
  return `/api/devices/${deviceId}/interfaces/${ifindex}`;
}

export function renameInterface(
  deviceId: number,
  ifindex: number,
  name: string,
): Promise<DeviceInterface> {
  return apiFetch(interfacePath(deviceId, ifindex), { method: "PATCH", body: { name } });
}

/** Sets an interface's role; setting the suggested role confirms it. */
export function setInterfaceRole(
  deviceId: number,
  ifindex: number,
  role: InterfaceRole,
): Promise<DeviceInterface> {
  return apiFetch(`${interfacePath(deviceId, ifindex)}/role`, { method: "PUT", body: { role } });
}

/** Removes an admin's role: the interface goes back to its suggestion, if any. */
export function clearInterfaceRole(deviceId: number, ifindex: number): Promise<DeviceInterface> {
  return apiFetch(`${interfacePath(deviceId, ifindex)}/role`, { method: "DELETE" });
}

/** Confirms every suggested role of a device. */
export function acceptRoleSuggestions(
  deviceId: number,
): Promise<{ accepted: number; interfaces: DeviceInterface[] }> {
  return apiFetch(`/api/devices/${deviceId}/accept-role-suggestions`, { method: "POST" });
}

/**
 * Returns a problem with an interface name, or null if it is acceptable.
 * An empty name is fine: it removes the name.
 */
export function validateInterfaceName(name: string): string | null {
  const trimmed = name.trim();
  if ([...trimmed].length > MAX_INTERFACE_NAME_LENGTH) {
    return `Use at most ${MAX_INTERFACE_NAME_LENGTH} characters.`;
  }
  if (trimmed.toLowerCase() === "router") {
    return "“router” is reserved for the device itself.";
  }
  if (/^[0-9]+$/.test(trimmed)) {
    return "A name can't be only digits; filters read numbers as interface numbers.";
  }
  return null;
}

/** Whether an interface's role is confirmed, only suggested, or missing. */
export type RoleState = "confirmed" | "suggested" | "unassigned";

export function roleState(iface: DeviceInterface): RoleState {
  if (iface.role === null) {
    return "unassigned";
  }
  return iface.role_source === "manual" ? "confirmed" : "suggested";
}

export interface RoleSummary {
  total: number;
  confirmed: number;
  suggested: number;
  unassigned: number;
}

/**
 * Counts interfaces by role state. Interfaces that haven't carried flows,
 * such as unused ports found by SNMP, can't affect totals, so they count
 * toward the total only.
 */
export function summarizeRoles(interfaces: DeviceInterface[]): RoleSummary {
  const summary: RoleSummary = { total: 0, confirmed: 0, suggested: 0, unassigned: 0 };
  for (const iface of interfaces) {
    summary.total++;
    if (iface.flows > 0) {
      summary[roleState(iface)]++;
    }
  }
  return summary;
}

/** Groups interfaces by device ID and counts their role states. */
export function summarizeRolesByDevice(interfaces: DeviceInterface[]): Map<number, RoleSummary> {
  const byDevice = new Map<number, DeviceInterface[]>();
  for (const iface of interfaces) {
    const list = byDevice.get(iface.device_id) ?? [];
    list.push(iface);
    byDevice.set(iface.device_id, list);
  }
  return new Map([...byDevice].map(([id, list]) => [id, summarizeRoles(list)]));
}

/** Describes the interfaces that still need an admin, or null if none do. */
export function unconfirmedMessage(summary: RoleSummary): string | null {
  const parts: string[] = [];
  if (summary.unassigned > 0) {
    parts.push(
      summary.unassigned === 1
        ? "1 interface has no role"
        : `${summary.unassigned} interfaces have no role`,
    );
  }
  if (summary.suggested > 0) {
    parts.push(
      summary.suggested === 1
        ? "1 suggested role is not confirmed"
        : `${summary.suggested} suggested roles are not confirmed`,
    );
  }
  return parts.length === 0 ? null : `${parts.join(", and ")}.`;
}

/**
 * A short note for a device's interfaces that need an admin: those without
 * a role first, then those whose suggested role is not confirmed. Null when
 * every role is confirmed.
 */
export function roleAttention(
  summary: RoleSummary,
): { severity: "missing" | "unconfirmed"; text: string } | null {
  if (summary.unassigned > 0) {
    return { severity: "missing", text: `${summary.unassigned} without a role` };
  }
  if (summary.suggested > 0) {
    return { severity: "unconfirmed", text: `${summary.suggested} to confirm` };
  }
  return null;
}

/** A name to show for an interface: its name, or its number. */
export function interfaceLabel(iface: DeviceInterface): string {
  return iface.display_name || `Interface ${iface.ifindex}`;
}

/** Formats a share from 0 to 1 as a whole percentage, such as "48%" or "<1%". */
export function formatShare(share: number): string {
  if (!Number.isFinite(share) || share <= 0) {
    return "0%";
  }
  const pct = Math.floor(share * 100);
  return pct === 0 ? "<1%" : `${pct}%`;
}
