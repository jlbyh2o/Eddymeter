import {
  type ChartType,
  DEFAULT_VIEW,
  type ExploreRequest,
  type ExploreResult,
  type ExploreSearch,
  type GroupValue,
  RANGE_PRESETS,
  type ResultRow,
  searchFromView,
} from "./explore";

// The home dashboard: a fixed set of widgets, each an ordinary Explore
// report, so names, counting rules, and resolution match Explore exactly.

/** The dashboard's time range presets, as relative ranges the API accepts. */
export const DASHBOARD_RANGES = RANGE_PRESETS.filter((p) => p.value !== "15m");

export const DEFAULT_DASHBOARD_RANGE = "24h";

/** The dashboard's state, as stored in the URL. */
export interface DashboardSearch {
  /** A preset from DASHBOARD_RANGES; omitted for the default. */
  r?: string;
  /** 1 to include records on ignored interfaces. */
  ig?: 1;
}

/** The dashboard's state with defaults filled in. */
export interface DashboardView {
  range: string;
  includeIgnored: boolean;
}

/** Validates raw search params from the URL, dropping anything invalid. */
export function validateDashboardSearch(raw: Record<string, unknown>): DashboardSearch {
  const out: DashboardSearch = {};
  const r = typeof raw.r === "string" ? raw.r : undefined;
  if (r && r !== DEFAULT_DASHBOARD_RANGE && DASHBOARD_RANGES.some((p) => p.value === r)) {
    out.r = r;
  }
  if (raw.ig === 1 || raw.ig === "1" || raw.ig === true) {
    out.ig = 1;
  }
  return out;
}

export function dashboardView(s: DashboardSearch): DashboardView {
  return { range: s.r ?? DEFAULT_DASHBOARD_RANGE, includeIgnored: s.ig === 1 };
}

export function dashboardSearch(v: DashboardView): DashboardSearch {
  const out: DashboardSearch = {};
  if (v.range !== DEFAULT_DASHBOARD_RANGE) {
    out.r = v.range;
  }
  if (v.includeIgnored) {
    out.ig = 1;
  }
  return out;
}

/** The directions the dashboard counts, in display order. */
export type ScopeDirection = "inbound" | "outbound" | "ignored";

/**
 * The directions the dashboard counts: internet traffic (inbound and
 * outbound), plus, when the view includes ignored interfaces, the records
 * on them, whose direction is "ignored".
 */
export function scopeDirections(v: DashboardView): ScopeDirection[] {
  return v.includeIgnored ? ["inbound", "outbound", "ignored"] : ["inbound", "outbound"];
}

/** The filter selecting the traffic the dashboard counts. */
export function scopeFilter(v: DashboardView): string {
  return v.includeIgnored
    ? "direction in (outbound, inbound, ignored)"
    : "direction in (outbound, inbound)";
}

/** How many items a top list shows. */
export const TOP_N = 10;

/**
 * The (device, direction) groups the device totals read: the report's
 * maximum, enough for every direction of 16 devices or more.
 */
export const DEVICE_GROUPS = 50;

export type WidgetId = "traffic" | "hosts" | "services" | "remoteAS" | "countries" | "devices";

/** A dashboard widget: its report and how its items open in Explore. */
export interface Widget {
  id: WidgetId;
  title: string;
  /**
   * Whether the report is filtered to the dashboard's scope (scopeFilter).
   * The traffic report isn't: it is grouped by direction instead, and also
   * tells whether any flows were recorded and which devices have
   * interfaces without a role.
   */
  scoped: boolean;
  groupBy: string[];
  limit: number;
  /** The group-by of the Explore view an item of the widget opens. */
  itemGroupBy: string[];
}

export const WIDGETS: Record<WidgetId, Widget> = {
  traffic: {
    id: "traffic",
    title: "Internet traffic",
    scoped: false,
    groupBy: ["direction"],
    limit: TOP_N,
    itemGroupBy: ["internal.host"],
  },
  hosts: {
    id: "hosts",
    title: "Top internal hosts",
    scoped: true,
    groupBy: ["internal.host"],
    limit: TOP_N,
    itemGroupBy: ["service"],
  },
  services: {
    id: "services",
    title: "Top services",
    scoped: true,
    groupBy: ["service"],
    limit: TOP_N,
    itemGroupBy: ["internal.host"],
  },
  remoteAS: {
    id: "remoteAS",
    title: "Top remote ASes",
    scoped: true,
    groupBy: ["remote.as"],
    limit: TOP_N,
    itemGroupBy: ["internal.host"],
  },
  countries: {
    id: "countries",
    title: "Top countries",
    scoped: true,
    groupBy: ["remote.country"],
    limit: TOP_N,
    itemGroupBy: ["remote.as"],
  },
  devices: {
    id: "devices",
    title: "Devices",
    scoped: true,
    groupBy: ["device", "direction"],
    limit: DEVICE_GROUPS,
    itemGroupBy: ["direction"],
  },
};

/** The report request of a widget. */
export function widgetRequest(w: Widget, v: DashboardView): ExploreRequest {
  return {
    range: v.range,
    ast: null,
    filter: w.scoped ? scopeFilter(v) : "",
    group_by: w.groupBy,
    metric: "bps",
    limit: w.limit,
    include_ignored: v.includeIgnored,
  };
}

/** Joins filter conditions with "and", skipping empty ones. */
export function andFilters(...conds: (string | undefined)[]): string {
  return conds.filter((c): c is string => !!c && c.trim() !== "").join(" and ");
}

/**
 * The Explore search params for a dashboard view, a filter, and a group-by:
 * the dashboard's time range and counting toggle, as bits per second.
 */
export function exploreSearch(
  v: DashboardView,
  filter: string,
  groupBy: string[],
  chart: ChartType = DEFAULT_VIEW.chart,
): ExploreSearch {
  return searchFromView({
    ...DEFAULT_VIEW,
    filter,
    range: v.range,
    groupBy,
    chart,
    includeIgnored: v.includeIgnored,
  });
}

/**
 * The Explore view of a whole widget ("Open in Explore"). The traffic chart
 * shows only the directions in scope, as lines, and so does its view.
 */
export function widgetExploreSearch(w: Widget, v: DashboardView): ExploreSearch {
  return exploreSearch(v, scopeFilter(v), w.groupBy, w.id === "traffic" ? "line" : undefined);
}

/**
 * The Explore view of one item of a widget: the widget's traffic narrowed
 * to the item, grouped by the widget's item group-by. Undefined if the item
 * can't be filtered on (it has no filter text).
 */
export function itemExploreSearch(
  w: Widget,
  v: DashboardView,
  value: GroupValue,
): ExploreSearch | undefined {
  if (!value.filter) {
    return undefined;
  }
  return exploreSearch(v, andFilters(w.scoped ? scopeFilter(v) : "", value.filter), w.itemGroupBy);
}

/**
 * The Explore view of a device's traffic, or of one direction of it when
 * direction is set. Undefined if the device can't be filtered on.
 */
export function deviceExploreSearch(
  v: DashboardView,
  device: GroupValue,
  direction?: GroupValue,
): ExploreSearch | undefined {
  if (!device.filter) {
    return undefined;
  }
  if (direction?.filter) {
    return exploreSearch(v, andFilters(device.filter, direction.filter), ["internal.host"]);
  }
  return exploreSearch(v, andFilters(scopeFilter(v), device.filter), ["direction"]);
}

/** The traffic report's rows for the directions in scope, in display order. */
export function chartRows(res: ExploreResult, v: DashboardView): ResultRow[] {
  const out: ResultRow[] = [];
  for (const d of scopeDirections(v)) {
    const row = res.rows.find((r) => r.values[0]?.value === d);
    if (row) {
      out.push(row);
    }
  }
  return out;
}

/** The traffic report limited to the directions in scope. */
export function scopedResult(res: ExploreResult, v: DashboardView): ExploreResult {
  return { ...res, rows: chartRows(res, v), other: undefined };
}

/** One device's totals for each direction in scope. */
export interface DeviceTotals {
  device: GroupValue;
  directions: Partial<Record<ScopeDirection, ResultRow>>;
  /** Bytes in every direction. */
  bytes: number;
}

/**
 * Pivots a (device, direction) report into one entry per device, largest
 * first.
 */
export function deviceTotals(res: ExploreResult): DeviceTotals[] {
  const byDevice = new Map<string, DeviceTotals>();
  for (const row of res.rows) {
    const [device, direction] = row.values;
    if (!device || !direction || !["inbound", "outbound", "ignored"].includes(direction.value)) {
      continue;
    }
    let d = byDevice.get(device.value);
    if (!d) {
      d = { device, directions: {}, bytes: 0 };
      byDevice.set(device.value, d);
    }
    d.directions[direction.value as ScopeDirection] = row;
    d.bytes += row.bytes;
  }
  return [...byDevice.values()].sort((a, b) => b.bytes - a.bytes);
}
