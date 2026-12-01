import { describe, expect, it } from "vitest";
import {
  andFilters,
  chartRows,
  dashboardSearch,
  dashboardView,
  deviceExploreSearch,
  deviceTotals,
  itemExploreSearch,
  scopeDirections,
  scopedResult,
  scopeFilter,
  validateDashboardSearch,
  WIDGETS,
  widgetExploreSearch,
  widgetRequest,
} from "./dashboard";
import type { ExploreResult, GroupValue, ResultRow } from "./explore";

const view = { range: "24h", includeIgnored: false };
const withIgnored = { range: "24h", includeIgnored: true };
const INTERNET = "direction in (outbound, inbound)";

function gv(value: string, filter?: string): GroupValue {
  return { value, label: value, filter };
}

function row(values: GroupValue[], bytes: number): ResultRow {
  return { values, bytes, packets: 1, flows: 1, value: bytes * 8, percent: 0, series: [] };
}

function result(rows: ResultRow[]): ExploreResult {
  return {
    from: "2026-11-30T10:00:00Z",
    to: "2026-11-30T11:00:00Z",
    step: 60,
    metric: "bps",
    resolution: "raw",
    group_by: [],
    times: [],
    rows,
    total: row([], 0),
    include_ignored: false,
    unknown_devices: [],
    notices: [],
  };
}

describe("dashboard search", () => {
  it("defaults to the last 24 hours, boundary counting", () => {
    expect(dashboardView(validateDashboardSearch({}))).toEqual(view);
  });

  it("keeps presets and the toggle, and drops anything else", () => {
    expect(validateDashboardSearch({ r: "7d", ig: "1" })).toEqual({ r: "7d", ig: 1 });
    expect(validateDashboardSearch({ r: "15m", ig: "0" })).toEqual({});
    expect(validateDashboardSearch({ r: "24h" })).toEqual({});
  });

  it("leaves defaults out of the URL", () => {
    expect(dashboardSearch(view)).toEqual({});
    expect(dashboardSearch({ range: "6h", includeIgnored: true })).toEqual({ r: "6h", ig: 1 });
  });
});

describe("scope", () => {
  it("is internet traffic, plus ignored interfaces when they are included", () => {
    expect(scopeDirections(view)).toEqual(["inbound", "outbound"]);
    expect(scopeFilter(view)).toBe(INTERNET);
    expect(scopeDirections(withIgnored)).toEqual(["inbound", "outbound", "ignored"]);
    expect(scopeFilter(withIgnored)).toBe("direction in (outbound, inbound, ignored)");
  });
});

describe("widget requests", () => {
  it("are ordinary report requests over the dashboard's range", () => {
    expect(widgetRequest(WIDGETS.hosts, { range: "7d", includeIgnored: true })).toEqual({
      range: "7d",
      ast: null,
      filter: "direction in (outbound, inbound, ignored)",
      group_by: ["internal.host"],
      metric: "bps",
      limit: 10,
      include_ignored: true,
    });
    // The traffic chart's report is unfiltered, grouped by direction.
    expect(widgetRequest(WIDGETS.traffic, view)).toMatchObject({
      filter: "",
      group_by: ["direction"],
    });
    expect(widgetRequest(WIDGETS.devices, view)).toMatchObject({
      filter: INTERNET,
      group_by: ["device", "direction"],
      limit: 50,
    });
  });
});

describe("Explore links", () => {
  it("opens a widget with its filter, group-by, range, and toggle", () => {
    expect(widgetExploreSearch(WIDGETS.services, view)).toEqual({
      f: INTERNET,
      r: "24h",
      g: "service",
    });
    expect(widgetExploreSearch(WIDGETS.traffic, { range: "1h", includeIgnored: true })).toEqual({
      // 1h and grouping by direction are Explore's defaults; the chart is
      // drawn as lines, as on the dashboard.
      f: "direction in (outbound, inbound, ignored)",
      c: "line",
      ig: 1,
    });
  });

  it("opens an item filtered to it, with a group-by that breaks it down", () => {
    const host = gv("10.0.20.15", "internal.host = 10.0.20.15");
    expect(itemExploreSearch(WIDGETS.hosts, view, host)).toEqual({
      f: `${INTERNET} and internal.host = 10.0.20.15`,
      r: "24h",
      g: "service",
    });
    const as = gv("13335", "remote.as = 13335");
    expect(itemExploreSearch(WIDGETS.remoteAS, view, as)?.g).toBe("internal.host");
    const country = gv("DE", "remote.country = DE");
    expect(itemExploreSearch(WIDGETS.countries, view, country)?.g).toBe("remote.as");
  });

  it("opens a traffic direction on its own", () => {
    expect(itemExploreSearch(WIDGETS.traffic, view, gv("inbound", "direction = inbound"))).toEqual({
      f: "direction = inbound",
      r: "24h",
      g: "internal.host",
    });
  });

  it("has no link for an item without filter text", () => {
    expect(itemExploreSearch(WIDGETS.countries, view, gv("??"))).toBeUndefined();
  });

  it("opens a device, or one direction of it", () => {
    const device = gv("1", 'device = "Edge router"');
    expect(deviceExploreSearch(view, device)).toEqual({
      f: `${INTERNET} and device = "Edge router"`,
      r: "24h",
    });
    expect(deviceExploreSearch(view, device, gv("outbound", "direction = outbound"))).toEqual({
      f: 'device = "Edge router" and direction = outbound',
      r: "24h",
      g: "internal.host",
    });
    expect(deviceExploreSearch(view, gv("1"))).toBeUndefined();
  });

  it("joins filters, skipping empty ones", () => {
    expect(andFilters("", "a = 1", undefined, "b = 2")).toBe("a = 1 and b = 2");
  });
});

describe("chartRows", () => {
  const res = result([
    row([gv("outbound")], 3),
    row([gv("internal")], 9),
    row([gv("ignored")], 2),
    row([gv("inbound")], 5),
    row([gv("unknown")], 1),
  ]);

  it("keeps the directions in scope, in display order", () => {
    expect(chartRows(res, view).map((r) => r.values[0]?.value)).toEqual(["inbound", "outbound"]);
    expect(chartRows(res, withIgnored).map((r) => r.values[0]?.value)).toEqual([
      "inbound",
      "outbound",
      "ignored",
    ]);
  });

  it("drops Other from the scoped result", () => {
    const scoped = scopedResult({ ...res, other: row([], 1) }, view);
    expect(scoped.rows).toHaveLength(2);
    expect(scoped.other).toBeUndefined();
  });
});

describe("deviceTotals", () => {
  it("pivots device and direction rows, busiest device first", () => {
    const a = gv("1", "device = a");
    const b = gv("2", "device = b");
    const totals = deviceTotals(
      result([
        row([a, gv("inbound")], 100),
        row([b, gv("inbound")], 80),
        row([b, gv("outbound")], 60),
        row([a, gv("outbound")], 10),
        row([a, gv("ignored")], 5),
        row([a, gv("internal")], 1000),
      ]),
    );
    expect(
      totals.map((d) => [
        d.device.value,
        d.directions.inbound?.bytes,
        d.directions.outbound?.bytes,
        d.directions.ignored?.bytes,
        d.bytes,
      ]),
    ).toEqual([
      ["2", 80, 60, undefined, 140],
      ["1", 100, 10, 5, 115],
    ]);
  });
});
