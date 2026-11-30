import { describe, expect, it } from "vitest";
import type { ExploreResult } from "./explore";
import {
  exportErrorMessage,
  exportParams,
  flowsExportURL,
  formatRecords,
  rawExportSize,
  summaryExportURL,
} from "./export";

function result(flows: number, over: Partial<ExploreResult> = {}): ExploreResult {
  const row = { values: [], bytes: 1, packets: 1, flows, value: 1, percent: 100, series: [] };
  return {
    from: "2026-11-30T11:00:00Z",
    to: "2026-11-30T12:00:00Z",
    step: 60,
    resolution: "raw",
    metric: "bytes",
    group_by: [
      { field: "remote.as", label: "Remote AS" },
      { field: "direction", label: "Direction" },
    ],
    times: [],
    rows: [],
    total: row,
    include_ignored: false,
    unknown_devices: [],
    notices: [],
    ...over,
  };
}

describe("export URLs", () => {
  it("use the report's absolute time range and settings", () => {
    const src = { result: result(5), filter: 'device = "Main Router"', limit: 20 };
    const p = exportParams(src);
    expect(Object.fromEntries(p)).toEqual({
      from: "2026-11-30T11:00:00Z",
      to: "2026-11-30T12:00:00Z",
      filter: 'device = "Main Router"',
      group_by: "remote.as,direction",
      metric: "bytes",
      limit: "20",
    });
    expect(summaryExportURL(src)).toBe(`/api/export/summary?${p}`);
  });

  it("send include_ignored and leave out an empty filter", () => {
    const p = exportParams({ result: result(5, { include_ignored: true }), filter: "", limit: 10 });
    expect(p.get("include_ignored")).toBe("1");
    expect(p.has("filter")).toBe(false);
  });

  it("leave grouping out of raw exports", () => {
    const url = flowsExportURL({ result: result(5), filter: "service = 443", limit: 10 });
    const p = new URLSearchParams(url.split("?")[1]);
    expect(url.startsWith("/api/export/flows?")).toBe(true);
    expect([...p.keys()].sort()).toEqual(["filter", "from", "to"]);
  });
});

describe("rawExportSize", () => {
  it("is capped only when more records match than the cap", () => {
    expect(rawExportSize(result(3_214_553), 1_000_000)).toEqual({
      matching: 3_214_553,
      rows: 1_000_000,
      capped: true,
    });
    expect(rawExportSize(result(1_000_000), 1_000_000).capped).toBe(false);
    expect(rawExportSize(result(0), 10)).toEqual({ matching: 0, rows: 0, capped: false });
  });
});

describe("formatRecords", () => {
  it("groups digits and pluralizes", () => {
    expect(formatRecords(1)).toBe("1 record");
    expect(formatRecords(1_000_000)).toBe("1,000,000 records");
  });
});

describe("exportErrorMessage", () => {
  it("explains common failures", () => {
    expect(exportErrorMessage(401)).toContain("session has expired");
    expect(exportErrorMessage(400)).toContain("Check the filter");
    expect(exportErrorMessage(503)).toBe("The export couldn't start (HTTP 503).");
  });
});
