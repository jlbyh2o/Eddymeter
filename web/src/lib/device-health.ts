import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";
import { type Device, devicesQueryKey, type HealthStatus, type HealthSummary } from "./devices";

export type HintSeverity = "warning" | "note";

export type HintKind =
  | "unassigned_interfaces"
  | "no_wan"
  | "overlapping_devices"
  | "duplicate_records"
  | "sampling_changed"
  | "sampling_mixed"
  | "public_lan_prefixes";

/** A prefix a public_lan_prefixes hint suggests adding as an internal network. */
export interface PrefixSuggestion {
  /** Such as "2001:db8:1:2::/64". */
  prefix: string;
  /** Its transit traffic in the last hour. */
  bytes: number;
  /** That traffic's share of the device's traffic, from 0 to 1. */
  share: number;
  /** A default name for a subnet label for it. */
  label_name: string;
}

/** A health check that found something. */
export interface HealthHint {
  kind: HintKind;
  severity: HintSeverity;
  title: string;
  detail: string;
  /** The ifIndex numbers the hint is about. */
  interfaces: number[];
  /** The other device of an overlapping_devices hint. */
  other_device_id?: number;
  /** The suggestions of a public_lan_prefixes hint, busiest first. */
  prefixes?: PrefixSuggestion[];
}

export interface FlowRatePoint {
  time: string;
  flows_per_second: number;
}

export interface SamplingRate {
  rate: number;
  records: number;
  first_seen: string;
  last_seen: string;
}

/** GET /api/devices/{id}/health. */
export interface DeviceHealth extends HealthSummary {
  device: Device;
  /** Stored flow records per second over the last day, in 5-minute buckets; null if unavailable. */
  flow_rate: FlowRatePoint[] | null;
  sampling_rates: SamplingRate[];
  hints: HealthHint[];
  /** When the traffic checks last ran; null if they haven't (devices that aren't approved). */
  checked_at: string | null;
  since: string | null;
  checks_failed: boolean;
  /** Prefixes an admin dismissed from the public_lan_prefixes hint (address-mode devices only). */
  dismissed_prefixes: string[];
}

/** How often the health report refreshes. The server caches its checks for a minute. */
export const HEALTH_REFRESH_MS = 30_000;

export function deviceHealthQueryOptions(id: number) {
  return queryOptions({
    queryKey: [...devicesQueryKey, id, "health"],
    queryFn: ({ signal }) => apiFetch<DeviceHealth>(`/api/devices/${id}/health`, { signal }),
    refetchInterval: HEALTH_REFRESH_MS,
  });
}

/** Stops suggesting a prefix as an internal network for a device (admins only). */
export function dismissPrefix(deviceId: number, prefix: string): Promise<void> {
  return apiFetch<void>(`/api/devices/${deviceId}/dismissed-prefixes`, {
    method: "POST",
    body: { prefix },
  });
}

/** Suggests a dismissed prefix again (admins only). */
export function restorePrefix(deviceId: number, prefix: string): Promise<void> {
  return apiFetch<void>(
    `/api/devices/${deviceId}/dismissed-prefixes/${encodeURIComponent(prefix)}`,
    { method: "DELETE" },
  );
}

/** Formats a share from 0 to 1, such as "12%" or "less than 1%". */
export function formatShare(share: number): string {
  if (share >= 0.995) {
    return "100%";
  }
  if (share < 0.01) {
    return "less than 1%";
  }
  if (share < 0.095) {
    return `${(share * 100).toFixed(1)}%`;
  }
  return `${Math.round(share * 100)}%`;
}

export const healthLabels: Record<HealthStatus, string> = {
  ok: "OK",
  warning: "Warning",
  not_receiving: "Not receiving",
};

/** Formats a sampling rate, such as "1 in 1,000" or "Unsampled". */
export function formatSamplingRate(rate: number): string {
  return rate <= 1 ? "Unsampled" : `1 in ${rate.toLocaleString()}`;
}

/** The id of the interfaces section on the device page, which hints link to. */
export const INTERFACES_SECTION_ID = "interfaces";
