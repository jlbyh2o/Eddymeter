import type { StorageReport } from "@/lib/storage";

const GB = 1_000_000_000;

/** A storage report with a week of flows, for tests. */
export function storageReport(overrides: Partial<StorageReport> = {}): StorageReport {
  return {
    measured_at: "2026-11-30T12:00:00Z",
    flows: { bytes: 7 * GB, rows: 70_000_000 },
    hourly: { bytes: GB, rows: 1_000_000 },
    other_clickhouse_bytes: 2_000_000,
    postgres_bytes: 12_000_000,
    disk: { path: "/var/lib/clickhouse/", free_bytes: 200 * GB, total_bytes: 500 * GB },
    days: [],
    growth: {
      flow_bytes_per_day: GB,
      hourly_bytes_per_day: 100_000_000,
      method: "median",
      complete_days: 7,
      sample_hours: 0,
      confidence: "high",
    },
    retention: { flow_days: 30, hourly_days: 365 },
    projection: {
      flow_days: 30,
      hourly_days: 365,
      flow_bytes: 31 * GB,
      hourly_bytes: 39_600_000_000,
      total_bytes: 70_600_000_000,
      additional_bytes: 62_600_000_000,
    },
    warnings: [],
    ...overrides,
  };
}

/** A storage report for a fresh install without flows. */
export function emptyStorageReport(): StorageReport {
  return storageReport({
    flows: { bytes: 0, rows: 0 },
    hourly: { bytes: 0, rows: 0 },
    growth: {
      flow_bytes_per_day: 0,
      hourly_bytes_per_day: 0,
      method: "none",
      complete_days: 0,
      sample_hours: 0,
      confidence: "none",
    },
    projection: null,
  });
}
