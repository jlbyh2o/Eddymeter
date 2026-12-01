import { describe, expect, it } from "vitest";
import { storageReport } from "@/test/storage";
import {
  growthBasis,
  lowFreeSpace,
  projectionFits,
  projectStorage,
  type StorageGrowth,
  storageWarningText,
} from "./storage";

const growth: StorageGrowth = {
  flow_bytes_per_day: 1000,
  hourly_bytes_per_day: 10,
  method: "median",
  complete_days: 7,
  sample_hours: 0,
  confidence: "high",
};

describe("projectStorage", () => {
  it("adds a day of flow records and a month of hourly totals", () => {
    expect(projectStorage(growth, 30, 365, 5000)).toEqual({
      flow_days: 30,
      hourly_days: 365,
      flow_bytes: 31_000,
      hourly_bytes: 3_960,
      total_bytes: 34_960,
      additional_bytes: 29_960,
    });
  });

  it("needs nothing more when less than is on disk now", () => {
    expect(projectStorage(growth, 1, 7, 100_000).additional_bytes).toBe(0);
  });

  it("matches the server's projection", () => {
    const report = storageReport();
    const p = report.projection;
    expect(
      projectStorage(report.growth, 30, 365, report.flows.bytes + report.hourly.bytes),
    ).toEqual(p);
  });
});

describe("lowFreeSpace", () => {
  const GB = 1e9;
  it("is low under 10% or 5 GB", () => {
    expect(lowFreeSpace({ path: "/", free_bytes: 99 * GB, total_bytes: 1000 * GB })).toBe(true);
    expect(lowFreeSpace({ path: "/", free_bytes: 4 * GB, total_bytes: 20 * GB })).toBe(true);
    expect(lowFreeSpace({ path: "/", free_bytes: 5 * GB, total_bytes: 50 * GB })).toBe(false);
  });
});

describe("projectionFits", () => {
  const disk = { path: "/", free_bytes: 500e9, total_bytes: 1000e9 };
  const p = projectStorage(growth, 30, 365, 0);
  it("keeps 10% of the disk, and at least 5 GB, free", () => {
    expect(projectionFits({ ...p, additional_bytes: 400e9 }, disk)).toBe(true);
    expect(projectionFits({ ...p, additional_bytes: 401e9 }, disk)).toBe(false);
    expect(projectionFits({ ...p, additional_bytes: 0 }, { ...disk, free_bytes: 1e9 })).toBe(true);
    expect(
      projectionFits(
        { ...p, additional_bytes: 1 },
        { path: "/", free_bytes: 6e9, total_bytes: 20e9 },
      ),
    ).toBe(true);
    expect(
      projectionFits(
        { ...p, additional_bytes: 2e9 },
        { path: "/", free_bytes: 6e9, total_bytes: 20e9 },
      ),
    ).toBe(false);
  });
});

describe("growthBasis", () => {
  it("says how the estimate was made", () => {
    expect(growthBasis(growth)).toMatch(/median of the last 7 full days. Confidence: high/);
    expect(growthBasis({ ...growth, complete_days: 3, confidence: "medium" })).toMatch(
      /3 full days.*Confidence: medium/,
    );
    expect(growthBasis({ ...growth, method: "latest_day", confidence: "low" })).toMatch(
      /one full day.*Confidence: low/,
    );
    expect(
      growthBasis({ ...growth, method: "partial_day", sample_hours: 5.7, confidence: "low" }),
    ).toMatch(/the 5 hours of flows/);
  });
});

describe("storageWarningText", () => {
  it("names the sizes", () => {
    const report = storageReport({
      disk: { path: "/", free_bytes: 3e9, total_bytes: 100e9 },
    });
    expect(storageWarningText("projection_exceeds_free", report)).toBe(
      "At the current flow rate, the retention settings need about 62.6 GB more disk space. 3.00 GB is free, and 10.0 GB of it should stay free.",
    );
    expect(storageWarningText("low_free_space", report)).toBe(
      "The ClickHouse data disk is almost full: 3.00 GB of 100 GB is free.",
    );
  });
});
