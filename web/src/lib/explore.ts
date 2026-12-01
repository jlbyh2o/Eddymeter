import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";
import type { Metric } from "./format";

// ---------------------------------------------------------------------------
// The filter language API (internal/api/filter.go).

export type Op =
  | "="
  | "!="
  | ">"
  | "<"
  | ">="
  | "<="
  | "in"
  | "not in"
  | "contains"
  | "not contains"
  | "within"
  | "not within";

/** A field of the filter language catalog. */
export interface Field {
  name: string;
  label: string;
  type: string;
  operators: Op[];
  values?: string[];
  hint: string;
  description: string;
  group_by: boolean;
  rollup: boolean;
  derived: boolean;
  either_side: boolean;
  accepts_none: boolean;
}

export interface FieldCatalog {
  fields: Field[];
  /** The builder's words for each operator, such as "is not one of". */
  operators: Record<Op, string>;
}

/** An error or notice about a filter. Offsets are UTF-16 code units. */
export interface Problem {
  severity: "error" | "info";
  code: string;
  start: number;
  end: number;
  message: string;
  hint?: string;
  fixes?: { start: number; end: number; replace: string }[];
}

export interface ChipValue {
  /** The value as written in the filter, quoted if needed. */
  text: string;
  /** The value for display. */
  label: string;
}

export interface Chip {
  field: string;
  field_label: string;
  op: Op;
  op_label: string;
  values: ChipValue[];
  text: string;
}

/** One item of the builder model; items are ANDed together. */
export type BuilderItem =
  | { kind: "chip"; chip: Chip; text: string }
  | { kind: "or"; chips: Chip[]; text: string }
  | { kind: "text"; text: string };

/** The server's description of a filter. */
export interface ParsedFilter {
  /** The filter's JSON form; null if it has errors. */
  ast: unknown;
  canonical: string;
  builder: BuilderItem[] | null;
  problems: Problem[];
  fields_used: string[];
  needs_raw: boolean;
  valid: boolean;
}

export interface Suggestion {
  insert: string;
  label: string;
  detail?: string;
}

export interface Completion {
  start: number;
  end: number;
  kind?: "field" | "operator" | "value" | "keyword";
  items: (Suggestion & { kind: string })[];
}

export const fieldsQueryOptions = queryOptions({
  queryKey: ["filter-fields"],
  queryFn: ({ signal }) => apiFetch<FieldCatalog>("/api/filter/fields", { signal }),
  staleTime: Number.POSITIVE_INFINITY,
});

export function parseFilterQueryOptions(text: string) {
  return queryOptions({
    queryKey: ["filter-parse", text],
    queryFn: ({ signal }) =>
      apiFetch<ParsedFilter>("/api/filter/parse", { method: "POST", body: { text }, signal }),
    staleTime: 30_000,
  });
}

export function fetchValues(
  field: string,
  op: string,
  q: string,
  signal?: AbortSignal,
): Promise<Suggestion[]> {
  const params = new URLSearchParams({ field, op, q, limit: "20" });
  return apiFetch<{ values: Suggestion[] }>(`/api/filter/values?${params}`, { signal }).then(
    (r) => r.values,
  );
}

export function completeFilter(
  text: string,
  cursor: number,
  signal?: AbortSignal,
): Promise<Completion> {
  return apiFetch<Completion>("/api/filter/complete", {
    method: "POST",
    body: { text, cursor, limit: 20 },
    signal,
  });
}

// ---------------------------------------------------------------------------
// The report API (internal/api/explore.go).

export interface GroupValue {
  value: string;
  name?: string;
  label: string;
  filter?: string;
  exclude?: string;
}

export interface ResultRow {
  values: GroupValue[];
  other?: boolean;
  bytes: number;
  packets: number;
  flows: number;
  value: number;
  percent: number;
  series: number[];
}

export interface ExploreResult {
  from: string;
  to: string;
  step: number;
  metric: Metric;
  /** The data the report read: raw flow records or hourly totals. */
  resolution: "raw" | "hourly";
  group_by: { field: string; label: string }[];
  times: number[];
  rows: ResultRow[];
  other?: ResultRow;
  total: ResultRow;
  include_ignored: boolean;
  unknown_devices: { id: number; name: string }[];
  notices: { code: string; message: string }[];
}

export interface ExploreRequest {
  range?: string;
  from?: string;
  to?: string;
  /** The filter's JSON form; null for none (or to use filter). */
  ast: unknown;
  /** The filter as text, used when ast is null. */
  filter?: string;
  group_by: string[];
  metric: Metric;
  limit: number;
  include_ignored: boolean;
}

export function runExplore(req: ExploreRequest, signal?: AbortSignal): Promise<ExploreResult> {
  return apiFetch<ExploreResult>("/api/explore/query", { method: "POST", body: req, signal });
}

// ---------------------------------------------------------------------------
// View state in the URL.

export type ChartType = "area" | "line" | "sankey";

/** The chart types, in the order the toggle shows them. */
export const CHART_TYPES: { value: ChartType; label: string }[] = [
  { value: "area", label: "Stacked" },
  { value: "line", label: "Lines" },
  { value: "sankey", label: "Sankey" },
];

/** Time range presets, as relative ranges the API accepts. */
export const RANGE_PRESETS = [
  { value: "15m", label: "Last 15 minutes" },
  { value: "1h", label: "Last hour" },
  { value: "6h", label: "Last 6 hours" },
  { value: "24h", label: "Last 24 hours" },
  { value: "7d", label: "Last 7 days" },
  { value: "30d", label: "Last 30 days" },
] as const;

/** The Explore page's view state, as stored in the URL. */
export interface ExploreSearch {
  /** Canonical filter text. */
  f?: string;
  /** Relative range ("1h"); ignored when from and to are set. */
  r?: string;
  /** Absolute range, ISO 8601. */
  from?: string;
  to?: string;
  /** Group-by fields, comma-separated. */
  g?: string;
  m?: Metric;
  c?: ChartType;
  n?: number;
  /** 1 to include records on ignored interfaces. */
  ig?: 1;
  /**
   * The ID of the saved view the page was opened from. It is not part of
   * the view state: changing the view keeps it, so the page can tell the
   * view has unsaved changes.
   */
  view?: number;
}

/** The view state with defaults filled in. */
export interface ExploreView {
  filter: string;
  range: string;
  from?: string;
  to?: string;
  groupBy: string[];
  metric: Metric;
  chart: ChartType;
  limit: number;
  includeIgnored: boolean;
}

export const DEFAULT_VIEW: ExploreView = {
  filter: "",
  range: "1h",
  groupBy: ["direction"],
  metric: "bps",
  chart: "area",
  limit: 10,
  includeIgnored: false,
};

const METRIC_VALUES: Metric[] = ["bps", "bytes", "packets", "flows"];
const RANGE_PATTERN = /^[1-9][0-9]{0,4}[mhd]$/;

function str(v: unknown): string | undefined {
  if (typeof v === "string") {
    return v;
  }
  if (typeof v === "number") {
    return String(v);
  }
  return undefined;
}

function validDate(s: string | undefined): s is string {
  return s !== undefined && !Number.isNaN(Date.parse(s));
}

/** Validates raw search params from the URL, dropping anything invalid. */
export function validateExploreSearch(raw: Record<string, unknown>): ExploreSearch {
  const out: ExploreSearch = {};
  const f = str(raw.f);
  if (f) {
    out.f = f;
  }
  const r = str(raw.r);
  if (r && RANGE_PATTERN.test(r)) {
    out.r = r;
  }
  const from = str(raw.from);
  const to = str(raw.to);
  if (validDate(from) && validDate(to) && Date.parse(from) < Date.parse(to)) {
    out.from = from;
    out.to = to;
  }
  const g = str(raw.g);
  if (g !== undefined) {
    out.g = g;
  }
  const m = str(raw.m);
  if (m && (METRIC_VALUES as string[]).includes(m)) {
    out.m = m as Metric;
  }
  const c = str(raw.c);
  const chart = CHART_TYPES.find((t) => t.value === c);
  if (chart) {
    out.c = chart.value;
  }
  const n = Number(raw.n);
  if (Number.isInteger(n) && n >= 1 && n <= 50) {
    out.n = n;
  }
  if (raw.ig === 1 || raw.ig === "1" || raw.ig === true) {
    out.ig = 1;
  }
  const view = Number(raw.view);
  if (Number.isSafeInteger(view) && view >= 1) {
    out.view = view;
  }
  return out;
}

/** Fills in defaults. */
export function viewFromSearch(s: ExploreSearch): ExploreView {
  return {
    filter: s.f ?? DEFAULT_VIEW.filter,
    range: s.r ?? DEFAULT_VIEW.range,
    from: s.from,
    to: s.to,
    groupBy:
      s.g === undefined ? DEFAULT_VIEW.groupBy : s.g.split(",").filter((x) => x.trim() !== ""),
    metric: s.m ?? DEFAULT_VIEW.metric,
    chart: s.c ?? DEFAULT_VIEW.chart,
    limit: s.n ?? DEFAULT_VIEW.limit,
    includeIgnored: s.ig === 1,
  };
}

/**
 * Writes a view as search params. Defaults are left out so links stay
 * short, unless keepDefaults is set: saved views keep them, so they don't
 * change if a default does.
 */
export function searchFromView(v: ExploreView, keepDefaults = false): ExploreSearch {
  const out: ExploreSearch = {};
  const keep = <T>(value: T, fallback: T) => keepDefaults || value !== fallback;
  if (v.filter !== "") {
    out.f = v.filter;
  }
  if (v.from && v.to) {
    out.from = v.from;
    out.to = v.to;
  } else if (keep(v.range, DEFAULT_VIEW.range)) {
    out.r = v.range;
  }
  if (keep(v.groupBy.join(","), DEFAULT_VIEW.groupBy.join(","))) {
    out.g = v.groupBy.join(",");
  }
  if (keep(v.metric, DEFAULT_VIEW.metric)) {
    out.m = v.metric;
  }
  if (keep(v.chart, DEFAULT_VIEW.chart)) {
    out.c = v.chart;
  }
  if (keep(v.limit, DEFAULT_VIEW.limit)) {
    out.n = v.limit;
  }
  if (v.includeIgnored) {
    out.ig = 1;
  }
  return out;
}

/** The time range part of a report request. */
export function rangeRequest(v: ExploreView): { range?: string; from?: string; to?: string } {
  if (v.from && v.to) {
    return { from: v.from, to: v.to };
  }
  return { range: v.range };
}

// ---------------------------------------------------------------------------
// Filter text, chips, and the builder model. Chips edit the filter as text:
// every change is written as canonical item texts joined with "and" and
// parsed again by the server, so the builder and text mode always edit the
// same filter.

const KEYWORDS = new Set(["and", "or", "not", "in", "contains", "within", "none"]);
const BARE = /^[A-Za-z0-9_.:/+-]+$/;

/** Writes a name as a filter value: bare when possible, quoted otherwise. */
export function quoteValue(s: string): string {
  if (BARE.test(s) && !KEYWORDS.has(s.toLowerCase())) {
    return s;
  }
  return `"${s.replace(/[\\"]/g, (c) => `\\${c}`)}"`;
}

/**
 * Turns what a user typed as a value into filter text: kept as is if it is
 * already quoted, quoted if it needs to be.
 */
export function valueText(typed: string): string {
  const t = typed.trim();
  if (/^".*"$/.test(t) || /^'.*'$/.test(t) || t === "none") {
    return t;
  }
  return quoteValue(t);
}

/** An editable chip: a field, an operator, and value texts. */
export interface ChipDraft {
  field: string;
  op: Op;
  values: ChipValue[];
}

/** Reports whether an operator takes a list. */
export function opTakesList(op: Op): boolean {
  return op === "in" || op === "not in" || op === "within" || op === "not within";
}

/** Writes a chip as filter text. */
export function chipText(c: ChipDraft): string {
  const vals = c.values.map((v) => v.text);
  if (c.op === "in" || c.op === "not in" || vals.length !== 1) {
    return `${c.field} ${c.op} (${vals.join(", ")})`;
  }
  return `${c.field} ${c.op} ${vals[0]}`;
}

/** An editable builder item. */
export type ItemDraft =
  | { kind: "chip"; chip: ChipDraft }
  | { kind: "or"; chips: ChipDraft[] }
  | { kind: "text"; text: string };

/** Converts the server's builder model into editable items. */
export function draftsFromBuilder(items: BuilderItem[]): ItemDraft[] {
  return items.map((it) => {
    switch (it.kind) {
      case "chip":
        return { kind: "chip", chip: chipDraft(it.chip) };
      case "or":
        return { kind: "or", chips: it.chips.map(chipDraft) };
      default:
        return { kind: "text", text: it.text };
    }
  });
}

function chipDraft(c: Chip): ChipDraft {
  return { field: c.field, op: c.op, values: c.values.map((v) => ({ ...v })) };
}

/** Writes an item as filter text that can be ANDed with other items. */
export function itemText(it: ItemDraft): string {
  switch (it.kind) {
    case "chip":
      return chipText(it.chip);
    case "or":
      if (it.chips.length === 1 && it.chips[0]) {
        return chipText(it.chips[0]);
      }
      return `(${it.chips.map(chipText).join(" or ")})`;
    default:
      return it.text;
  }
}

/** Writes builder items as filter text. */
export function composeFilter(items: ItemDraft[]): string {
  return items
    .filter((it) => it.kind !== "or" || it.chips.length > 0)
    .map(itemText)
    .join(" and ");
}

/**
 * Adds a condition (such as a table cell's filter) to a filter. items is the
 * filter's builder model if known; without it, the current text is wrapped
 * in parentheses so the new condition applies to all of it.
 */
export function addCondition(current: string, items: BuilderItem[] | null, cond: string): string {
  return addConditions(current, items, [cond]);
}

/**
 * Adds several conditions to a filter at once, as addCondition does,
 * leaving out any the filter already has.
 */
export function addConditions(
  current: string,
  items: BuilderItem[] | null,
  conds: string[],
): string {
  const unique = conds.filter((c, i) => conds.indexOf(c) === i);
  if (current.trim() === "") {
    return unique.join(" and ");
  }
  if (items) {
    const have = new Set(items.map((it) => it.text));
    const added = unique.filter((c) => !have.has(c));
    if (added.length === 0) {
      return current;
    }
    return [...items.map((it) => it.text), ...added].join(" and ");
  }
  return [`(${current})`, ...unique].join(" and ");
}

/** Quick direction filters shown above the chart. */
export const DIRECTION_FILTERS = [
  { label: "All", values: [] as string[] },
  { label: "Internet", values: ["outbound", "inbound"] },
  { label: "Outbound", values: ["outbound"] },
  { label: "Inbound", values: ["inbound"] },
  { label: "Internal", values: ["internal"] },
  { label: "Router", values: ["router"] },
];

function isDirectionChip(it: BuilderItem): it is Extract<BuilderItem, { kind: "chip" }> {
  return (
    it.kind === "chip" &&
    it.chip.field === "direction" &&
    (it.chip.op === "=" || it.chip.op === "in")
  );
}

/**
 * Returns the directions a filter selects with a top-level
 * `direction = …` or `direction in (…)` condition, sorted; [] if none.
 */
export function selectedDirections(items: BuilderItem[] | null): string[] {
  const chip = items?.find(isDirectionChip);
  if (!chip) {
    return [];
  }
  return chip.chip.values.map((v) => v.text).sort();
}

/**
 * Replaces a filter's top-level direction condition with one selecting
 * values (none for []), keeping every other condition.
 */
export function withDirections(items: BuilderItem[], values: string[]): string {
  const texts = items.filter((it) => !isDirectionChip(it)).map((it) => it.text);
  if (values.length === 1) {
    texts.push(`direction = ${values[0]}`);
  } else if (values.length > 1) {
    texts.push(`direction in (${values.join(", ")})`);
  }
  return texts.join(" and ");
}
