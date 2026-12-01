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
  | "sampling_mixed";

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
