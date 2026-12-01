import { LineChart } from "echarts/charts";
import {
  BrushComponent,
  GridComponent,
  LegendComponent,
  TooltipComponent,
} from "echarts/components";
import * as echarts from "echarts/core";
import { CanvasRenderer } from "echarts/renderers";
import { useEffect, useRef } from "react";
import type { ChartType, ExploreResult } from "@/lib/explore";
import { formatMetric, formatTime } from "@/lib/format";
import { useResolvedTheme } from "@/lib/theme";

echarts.use([
  LineChart,
  GridComponent,
  TooltipComponent,
  LegendComponent,
  BrushComponent,
  CanvasRenderer,
]);

/**
 * Categorical colors in a fixed order, validated for color-vision
 * deficiencies on light and dark surfaces. More series than colors fold
 * into "Other", which is gray.
 */
export const COLORS = {
  light: ["#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2", "#ec4647"],
  dark: ["#338ced", "#e76624", "#00a888", "#d28e05", "#e24d8b", "#0aac23", "#9887ef", "#eb6263"],
};
export const OTHER_COLOR = { light: "#a3a3a3", dark: "#6b6b6b" };
export const MAX_SERIES = COLORS.light.length;

/** The color of the i-th top row's series (i < MAX_SERIES). */
export function seriesColor(i: number, dark = false): string {
  const palette = dark ? COLORS.dark : COLORS.light;
  return palette[i % palette.length] ?? "#257de0";
}

export interface ChartSeries {
  name: string;
  color: string;
  data: number[];
}

/**
 * Builds the chart's series from a report: the top rows, each in its own
 * color, then "Other" (the report's Other plus rows past the colors).
 */
export function chartSeries(res: ExploreResult, dark = false): ChartSeries[] {
  const palette = dark ? COLORS.dark : COLORS.light;
  const out: ChartSeries[] = [];
  const shown = res.rows.slice(0, MAX_SERIES);
  for (const [i, row] of shown.entries()) {
    out.push({
      name: row.values.length > 0 ? row.values.map((v) => v.label).join(" · ") : "Total",
      color: palette[i] ?? palette[0] ?? "#257de0",
      data: row.series,
    });
  }
  const folded = res.rows.slice(MAX_SERIES);
  if (res.other) {
    folded.push(res.other);
  }
  if (folded.length > 0) {
    const data = res.times.map((_, t) => folded.reduce((sum, r) => sum + (r.series[t] ?? 0), 0));
    out.push({ name: "Other", color: dark ? OTHER_COLOR.dark : OTHER_COLOR.light, data });
  }
  return out;
}

const HTML_ESCAPES: Record<string, string> = {
  "&": "&amp;",
  "<": "&lt;",
  ">": "&gt;",
  '"': "&quot;",
  "'": "&#39;",
};

export function escapeHTML(s: string): string {
  return s.replace(/[&<>"']/g, (c) => HTML_ESCAPES[c] ?? c);
}

interface TooltipParam {
  marker?: string;
  seriesName?: string;
  value?: [number, number];
}

/** The axis tooltip: the bucket's time, then each series' value. */
export function tooltipHTML(
  params: unknown,
  metric: ExploreResult["metric"],
  timeZone: string,
): string {
  const list = (Array.isArray(params) ? params : [params]) as TooltipParam[];
  const t = list[0]?.value?.[0];
  const lines = list.map(
    (p) =>
      `${p.marker ?? ""}${escapeHTML(p.seriesName ?? "")}: <b>${escapeHTML(formatMetric(metric, p.value?.[1] ?? 0))}</b>`,
  );
  const head = t === undefined ? "" : `${escapeHTML(formatTime(t, timeZone))}<br/>`;
  return head + lines.join("<br/>");
}

/**
 * Chart chrome for each theme, matching the UI's color tokens (ECharts
 * draws on a canvas, which can't use the CSS variables directly).
 */
export const CHART_THEMES = {
  light: {
    text: "#5c6678",
    grid: "#e3e8f0",
    pointer: "#94a3b8",
    surface: "#ffffff",
    tooltip: { background: "#ffffff", border: "#d8e0ec", text: "#141c2b" },
    pageIcon: { active: "#475569", inactive: "#cbd5e1" },
  },
  dark: {
    text: "#98a4b8",
    grid: "#253042",
    pointer: "#64748b",
    surface: "#151c28",
    tooltip: { background: "#1b2434", border: "#2f3d54", text: "#f1f5f9" },
    pageIcon: { active: "#cbd5e1", inactive: "#475569" },
  },
};

interface TrafficChartProps {
  result: ExploreResult;
  chart: ChartType;
  /** The time zone to show times in. */
  timeZone: string;
  /** Called with a time range (Unix ms) when the user brushes the chart. */
  onZoom: (from: number, to: number) => void;
  /**
   * Called with the index of a top row (result.rows) when its series is
   * clicked; series are clickable only if this is set.
   */
  onSeriesClick?: (row: number) => void;
  /** Whether to show the built-in ECharts legend; defaults to true when multiple series exist. */
  showLegend?: boolean;
  /** Classes for the chart's box; the default is h-80. */
  className?: string;
}

/**
 * Traffic over time: a stacked area or line chart of the top groups and
 * Other. Dragging across the chart zooms the time range.
 */
export function TrafficChart({
  result,
  chart,
  timeZone,
  onZoom,
  onSeriesClick,
  showLegend = true,
  className = "h-80",
}: TrafficChartProps) {
  const dark = useResolvedTheme() === "dark";
  const el = useRef<HTMLDivElement>(null);
  const inst = useRef<echarts.ECharts | null>(null);
  const zoom = useRef(onZoom);
  zoom.current = onZoom;
  const seriesClick = useRef(onSeriesClick);
  seriesClick.current = onSeriesClick;
  const clickable = onSeriesClick !== undefined;
  // The number of series that are top rows; the rest is "Other".
  const rowSeries = useRef(0);
  rowSeries.current = Math.min(result.rows.length, MAX_SERIES);

  useEffect(() => {
    if (!el.current) {
      return;
    }
    const c = echarts.init(el.current, undefined, { renderer: "canvas" });
    inst.current = c;
    c.on("brushEnd", (params: unknown) => {
      const areas = (params as { areas?: { coordRange?: [number, number] }[] }).areas;
      const range = areas?.[0]?.coordRange;
      c.dispatchAction({ type: "brush", areas: [] });
      if (range && range[1] - range[0] >= 60_000) {
        zoom.current(Math.round(range[0]), Math.round(range[1]));
      }
    });
    c.on("click", (params: unknown) => {
      const { componentType, seriesIndex } = params as {
        componentType?: string;
        seriesIndex?: number;
      };
      // The series after the top rows is "Other", which has no row.
      if (
        componentType === "series" &&
        seriesIndex !== undefined &&
        seriesIndex < rowSeries.current
      ) {
        seriesClick.current?.(seriesIndex);
      }
    });
    const resize = new ResizeObserver(() => c.resize());
    resize.observe(el.current);
    return () => {
      resize.disconnect();
      c.dispose();
      inst.current = null;
    };
  }, []);

  useEffect(() => {
    const c = inst.current;
    if (!c) {
      return;
    }
    const theme = dark ? CHART_THEMES.dark : CHART_THEMES.light;
    const { text, grid, surface } = theme;
    const series = chartSeries(result, dark);
    const metric = result.metric;
    const from = Date.parse(result.from);
    const to = Date.parse(result.to);
    const withDate = to - from > 24 * 3_600_000;
    const legendVisible = showLegend && series.length > 1;
    c.setOption(
      {
        animation: false,
        backgroundColor: "transparent",
        textStyle: { color: text },
        grid: {
          left: 8,
          right: 16,
          top: 16,
          bottom: legendVisible ? 36 : 8,
          containLabel: true,
        },
        legend: {
          show: legendVisible,
          bottom: 0,
          type: "scroll",
          textStyle: { color: text },
          icon: "roundRect",
          pageTextStyle: { color: text },
          pageIconColor: theme.pageIcon.active,
          pageIconInactiveColor: theme.pageIcon.inactive,
        },
        tooltip: {
          trigger: "axis",
          axisPointer: { type: "line", lineStyle: { color: theme.pointer } },
          backgroundColor: theme.tooltip.background,
          borderColor: theme.tooltip.border,
          textStyle: { color: theme.tooltip.text },
          formatter: (params: unknown) => tooltipHTML(params, metric, timeZone),
        },
        xAxis: {
          type: "time",
          min: from,
          max: to,
          axisLine: { lineStyle: { color: grid } },
          axisLabel: {
            color: text,
            hideOverlap: true,
            formatter: (v: number) => formatTime(v, timeZone, withDate),
          },
          splitLine: { show: false },
        },
        yAxis: {
          type: "value",
          axisLabel: { color: text, formatter: (v: number) => formatMetric(metric, v) },
          splitLine: { lineStyle: { color: grid } },
        },
        brush: {
          xAxisIndex: 0,
          brushType: "lineX",
          brushMode: "single",
          brushStyle: { color: "rgba(37,125,224,0.12)", borderColor: "rgba(37,125,224,0.6)" },
        },
        toolbox: { show: false },
        series: series.map((s, i) => ({
          name: s.name,
          type: "line",
          stack: chart === "area" ? "total" : undefined,
          showSymbol: false,
          symbolSize: 8,
          lineStyle: { width: 2, color: s.color },
          itemStyle: { color: s.color, borderColor: surface },
          areaStyle: chart === "area" ? { color: s.color, opacity: 0.85 } : undefined,
          emphasis: { focus: "series" },
          // Only clickable charts change ECharts' default cursor.
          ...(clickable && {
            triggerLineEvent: true,
            cursor: i < rowSeries.current ? "pointer" : "default",
          }),
          data: result.times.map((t, i) => [t, s.data[i] ?? 0]),
        })),
      },
      { notMerge: true },
    );
    c.dispatchAction({
      type: "takeGlobalCursor",
      key: "brush",
      brushOption: { brushType: "lineX", brushMode: "single" },
    });
  }, [result, chart, timeZone, dark, clickable, showLegend]);

  return (
    <div
      ref={el}
      className={`${className} w-full`}
      role="img"
      aria-label={`Traffic over time from ${formatTime(Date.parse(result.from), timeZone)} to ${formatTime(Date.parse(result.to), timeZone)}. Drag across the chart to zoom in.`}
    />
  );
}
