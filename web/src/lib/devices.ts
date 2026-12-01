import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

export type DeviceStatus = "pending" | "approved" | "ignored";

/** The collector's counters for a device, since it started tracking it. */
export interface DeviceLive {
  /** When the collector started tracking the device; the counters start here. */
  since: string;
  packets: number;
  bytes: number;
  flows: number;
  decode_errors: number;
  unsupported: number;
  template_misses: number;
  dropped_sets: number;
  rejected_templates: number;
  queue_drops: number;
  /** The latest problem with the device's packets, or "". */
  last_error: string;
  last_error_at: string | null;
}

export type HealthStatus = "ok" | "warning" | "not_receiving";

/** A device's health status and the reasons for it. */
export interface HealthSummary {
  status: HealthStatus;
  reasons: string[];
}

/**
 * How a device's traffic direction is derived: from the roles of each
 * record's interfaces, or from whether its addresses are internal.
 */
export type DirectionFrom = "interfaces" | "addresses";

/** A flow exporter, as returned by /api/devices. */
export interface Device {
  id: number;
  address: string;
  name: string;
  status: DeviceStatus;
  vendor_hint: string;
  direction_from: DirectionFrom;
  protocol: string;
  first_seen: string;
  last_seen: string;
  /** Export packets per second. */
  packet_rate: number;
  /** Flow records per second. */
  flow_rate: number;
  /** Null when the collector is not tracking the device (it has been idle). */
  live: DeviceLive | null;
  created_at: string;
  updated_at: string;
  /** Set in device lists for approved devices. */
  health?: HealthSummary;
}

/** The server's maximum device name length (internal/devices). */
export const MAX_DEVICE_NAME_LENGTH = 64;

/** How often device lists refresh, so new exporters show up on their own. */
export const DEVICES_REFRESH_MS = 5_000;

export const devicesQueryKey = ["devices"] as const;

export const devicesQueryOptions = queryOptions({
  queryKey: devicesQueryKey,
  queryFn: async ({ signal }) =>
    (await apiFetch<{ devices: Device[] }>("/api/devices", { signal })).devices,
  refetchInterval: DEVICES_REFRESH_MS,
});

export function deviceQueryOptions(id: number) {
  return queryOptions({
    queryKey: [...devicesQueryKey, id],
    queryFn: ({ signal }) => apiFetch<Device>(`/api/devices/${id}`, { signal }),
    refetchInterval: DEVICES_REFRESH_MS,
  });
}

export function approveDevice(id: number, name: string): Promise<Device> {
  return apiFetch<Device>(`/api/devices/${id}/approve`, { method: "POST", body: { name } });
}

export function renameDevice(id: number, name: string): Promise<Device> {
  return apiFetch<Device>(`/api/devices/${id}`, { method: "PATCH", body: { name } });
}

export function ignoreDevice(id: number): Promise<Device> {
  return apiFetch<Device>(`/api/devices/${id}/ignore`, { method: "POST" });
}

export function unignoreDevice(id: number): Promise<Device> {
  return apiFetch<Device>(`/api/devices/${id}/unignore`, { method: "POST" });
}

export function setDeviceDirectionFrom(id: number, directionFrom: DirectionFrom): Promise<Device> {
  return apiFetch<Device>(`/api/devices/${id}/direction`, {
    method: "PUT",
    body: { direction_from: directionFrom },
  });
}

export function deleteDevice(id: number): Promise<void> {
  return apiFetch<void>(`/api/devices/${id}`, { method: "DELETE" });
}

/** Returns a problem with a device name, or null if it is acceptable. */
export function validateDeviceName(name: string): string | null {
  const trimmed = name.trim();
  if (trimmed === "") {
    return "Enter a name for the device.";
  }
  if ([...trimmed].length > MAX_DEVICE_NAME_LENGTH) {
    return `Use at most ${MAX_DEVICE_NAME_LENGTH} characters.`;
  }
  return null;
}

/** Splits devices into those waiting for approval and the rest. */
export function partitionDevices(devices: Device[]): { pending: Device[]; others: Device[] } {
  const pending: Device[] = [];
  const others: Device[] = [];
  for (const device of devices) {
    (device.status === "pending" ? pending : others).push(device);
  }
  // Newest first, so a device that just started sending is at the top.
  pending.sort((a, b) => b.first_seen.localeCompare(a.first_seen));
  others.sort((a, b) => a.name.localeCompare(b.name) || a.id - b.id);
  return { pending, others };
}

/** A name to show for a device: its name, or its address before it has one. */
export function deviceLabel(device: Device): string {
  return device.name || device.address;
}

/** Formats a per-second rate, such as "12.5/s" or "1,234/s". */
export function formatRate(perSecond: number): string {
  if (!Number.isFinite(perSecond) || perSecond <= 0) {
    return "0/s";
  }
  const digits = perSecond < 10 ? 1 : 0;
  const text = perSecond.toLocaleString(undefined, {
    minimumFractionDigits: 0,
    maximumFractionDigits: digits,
  });
  return text === "0" ? "<0.1/s" : `${text}/s`;
}

/** Formats how long ago a time was, such as "just now" or "5 minutes ago". */
export function formatAgo(value: string, now: Date = new Date()): string {
  const seconds = Math.round((now.getTime() - new Date(value).getTime()) / 1000);
  if (seconds < 60) {
    return "just now";
  }
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["day", 86_400],
    ["hour", 3_600],
    ["minute", 60],
  ];
  const format = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  for (const [unit, size] of units) {
    if (seconds >= size) {
      return format.format(-Math.floor(seconds / size), unit);
    }
  }
  return "just now";
}
