import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";
import { formatBytes } from "./format";

/** A table's size on disk. */
export interface TableUsage {
  bytes: number;
  rows: number;
}

/** The flow data received on one UTC day. */
export interface StorageDay {
  /** YYYY-MM-DD. */
  date: string;
  flow_bytes: number;
  hourly_bytes: number;
  /** Whether flows arrived for the whole day. */
  complete: boolean;
}

export type GrowthMethod = "median" | "latest_day" | "partial_day" | "none";
export type GrowthConfidence = "high" | "medium" | "low" | "none";

/** The estimated amount of flow data added per day. */
export interface StorageGrowth {
  flow_bytes_per_day: number;
  hourly_bytes_per_day: number;
  method: GrowthMethod;
  /** The number of complete days the estimate uses. */
  complete_days: number;
  /** The hours of data a partial-day estimate extrapolates from. */
  sample_hours: number;
  confidence: GrowthConfidence;
}

/** The disk space flow data will use once the retention is reached. */
export interface StorageProjection {
  flow_days: number;
  hourly_days: number;
  flow_bytes: number;
  hourly_bytes: number;
  total_bytes: number;
  /** How much more than the flow data on disk now it needs; 0 if less. */
  additional_bytes: number;
}

export type StorageWarning = "projection_exceeds_free" | "low_free_space";

/** The storage report, from /api/storage (admins only). */
export interface StorageReport {
  measured_at: string;
  flows: TableUsage;
  hourly: TableUsage;
  other_clickhouse_bytes: number;
  /** null if it couldn't be read. */
  postgres_bytes: number | null;
  /** The ClickHouse data disk, or null if unknown. */
  disk: { path: string; free_bytes: number; total_bytes: number } | null;
  days: StorageDay[];
  growth: StorageGrowth;
  /** The saved retention the projection is for. */
  retention: { flow_days: number; hourly_days: number };
  /** null until the growth is known. */
  projection: StorageProjection | null;
  warnings: StorageWarning[];
}

export const storageQueryKey = ["storage"] as const;

export const storageQueryOptions = queryOptions({
  queryKey: storageQueryKey,
  queryFn: ({ signal }) => apiFetch<StorageReport>("/api/storage", { signal }),
  // The server measures at most once a minute; disk use changes slowly.
  staleTime: 60_000,
  refetchInterval: 15 * 60_000,
  retry: false,
});

/**
 * Extra days of data kept beyond the retention, as on the server. Flow
 * records are deleted a whole day at a time, and hourly totals a whole
 * month at a time.
 */
export const EXTRA_FLOW_DAYS = 1;
export const EXTRA_HOURLY_DAYS = 31;

/** Free space below this share of the disk is low. */
export const LOW_FREE_FRACTION = 0.1;
/** Free space below this many bytes is low, whatever the disk size. */
export const LOW_FREE_BYTES = 5_000_000_000;

/**
 * Projects the disk space flow data will use when flow records are kept for
 * flowDays and hourly totals for hourlyDays, at growth. currentBytes is the
 * flow data on disk now. It matches the server's projection.
 */
export function projectStorage(
  growth: StorageGrowth,
  flowDays: number,
  hourlyDays: number,
  currentBytes: number,
): StorageProjection {
  const flowBytes = growth.flow_bytes_per_day * (Math.max(flowDays, 0) + EXTRA_FLOW_DAYS);
  const hourlyBytes = growth.hourly_bytes_per_day * (Math.max(hourlyDays, 0) + EXTRA_HOURLY_DAYS);
  const total = flowBytes + hourlyBytes;
  return {
    flow_days: flowDays,
    hourly_days: hourlyDays,
    flow_bytes: flowBytes,
    hourly_bytes: hourlyBytes,
    total_bytes: total,
    additional_bytes: Math.max(total - currentBytes, 0),
  };
}

/** The size of the flow data on disk now. */
export function flowDataBytes(report: StorageReport): number {
  return report.flows.bytes + report.hourly.bytes;
}

type StorageDisk = NonNullable<StorageReport["disk"]>;

/**
 * The free space that should always stay free: 10% of the disk, and at
 * least 5 GB. ClickHouse needs room to merge data, and stops storing flows
 * when the disk is full.
 */
export function diskReserve(disk: StorageDisk): number {
  return Math.max(LOW_FREE_BYTES, Math.floor(disk.total_bytes * LOW_FREE_FRACTION));
}

/** Whether the disk has less than its reserve free. */
export function lowFreeSpace(disk: StorageDisk): boolean {
  return disk.free_bytes < diskReserve(disk);
}

/** Whether the disk has room for p while keeping its reserve free. */
export function projectionFits(p: StorageProjection, disk: StorageDisk): boolean {
  return p.additional_bytes === 0 || p.additional_bytes <= disk.free_bytes - diskReserve(disk);
}

/** Describes how the growth was estimated and how far to trust it. */
export function growthBasis(growth: StorageGrowth): string {
  switch (growth.method) {
    case "median":
      return growth.confidence === "high"
        ? `Based on the median of the last ${growth.complete_days} full days. Confidence: high.`
        : `Based on the median of ${growth.complete_days} full days of flows. Confidence: medium; it improves after a week.`;
    case "latest_day":
      return "Based on the one full day of flows so far. Confidence: low; it improves after a week.";
    case "partial_day": {
      const hours = Math.floor(growth.sample_hours);
      return `Extrapolated from the ${hours} ${hours === 1 ? "hour" : "hours"} of flows received so far. Confidence: low; it improves after a full day.`;
    }
    case "none":
      return "There aren't enough flows yet for an estimate.";
  }
}

/** The message for a storage warning. */
export function storageWarningText(warning: StorageWarning, report: StorageReport): string {
  const disk = report.disk;
  switch (warning) {
    case "projection_exceeds_free": {
      const p = report.projection;
      return p && disk
        ? `At the current flow rate, the retention settings need about ${formatBytes(p.additional_bytes)} more disk space. ${formatBytes(disk.free_bytes)} is free, and ${formatBytes(diskReserve(disk))} of it should stay free.`
        : "At the current flow rate, the retention settings need more disk space than is free.";
    }
    case "low_free_space":
      return disk
        ? `The ClickHouse data disk is almost full: ${formatBytes(disk.free_bytes)} of ${formatBytes(disk.total_bytes)} is free.`
        : "The ClickHouse data disk is almost full.";
  }
}
