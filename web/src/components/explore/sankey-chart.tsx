import { SankeyChart as EChartsSankey } from "echarts/charts";
import { TooltipComponent } from "echarts/components";
import * as echarts from "echarts/core";
import { CanvasRenderer } from "echarts/renderers";
import { useEffect, useMemo, useRef } from "react";
import type { ExploreResult } from "@/lib/explore";
import { formatMetric, formatPercent } from "@/lib/format";
import { useResolvedTheme } from "@/lib/theme";
import { CHART_THEMES, COLORS, escapeHTML, OTHER_COLOR } from "./traffic-chart";

echarts.use([EChartsSankey, TooltipComponent, CanvasRenderer]);

/** The most group-by dimensions a Sankey diagram shows, one per column. */
export const MAX_SANKEY_DIMENSIONS = 3;

export interface SankeyNode {
  /** Unique across columns: the same value in two columns is two nodes. */
  id: string;
  /** The friendly label shown on the chart. */
  name: string;
  column: number;
  /** Filter text matching the node's value; undefined for Other. */
  filter?: string;
  other: boolean;
  /** The metric through the node. */
  value: number;
  color: string;
}

export interface SankeyLink {
  source: string;
  target: string;
  value: number;
  /** Filter texts matching both ends, for those that have one. */
  filters: string[];
}

export interface SankeyData {
  /** The dimensions shown, one per column. */
  dimensions: ExploreResult["group_by"];
  /** Nodes per column, largest first, Other last. */
  nodes: SankeyNode[];
  links: SankeyLink[];
  /** True if the report has more dimensions than the diagram shows. */
  truncated: boolean;
}

/** The id of the Other node of a column; values are keyed with "=". */
function otherID(column: number): string {
  return `${column}#other`;
}

/**
 * Builds a Sankey diagram from a report: one column per group-by dimension
 * (the first three), one node per distinct value in a column, and a link
 * between adjacent columns for each pair of values, summed over the top
 * rows. Everything outside the top rows flows through an Other node in each
 * column. Returns null for fewer than two dimensions.
 */
export function sankeyData(res: ExploreResult, dark = false): SankeyData | null {
  if (res.group_by.length < 2) {
    return null;
  }
  const dimensions = res.group_by.slice(0, MAX_SANKEY_DIMENSIONS);
  const cols = dimensions.length;
  const columns = dimensions.map(() => new Map<string, Omit<SankeyNode, "color">>());
  const links = new Map<string, SankeyLink>();

  const addNode = (col: number, node: Omit<SankeyNode, "color" | "value">, value: number) => {
    const m = columns[col];
    if (!m) {
      return;
    }
    const n = m.get(node.id);
    if (n) {
      n.value += value;
    } else {
      m.set(node.id, { ...node, value });
    }
  };
  const addLink = (
    source: SankeyNode["id"],
    target: SankeyNode["id"],
    value: number,
    filters: string[],
  ) => {
    const key = `${source}\n${target}`;
    const l = links.get(key);
    if (l) {
      l.value += value;
    } else {
      links.set(key, { source, target, value, filters });
    }
  };
  const addPath = (path: Omit<SankeyNode, "color" | "value">[], value: number) => {
    path.forEach((n, i) => {
      addNode(i, n, value);
      const next = path[i + 1];
      if (next) {
        addLink(
          n.id,
          next.id,
          value,
          [n.filter, next.filter].filter((f): f is string => f !== undefined),
        );
      }
    });
  };

  for (const row of res.rows) {
    if (!(row.value > 0)) {
      continue;
    }
    addPath(
      dimensions.map((_, i) => {
        const v = row.values[i];
        return {
          id: `${i}=${v?.value ?? ""}`,
          name: v?.label ?? "",
          column: i,
          filter: v?.filter || undefined,
          other: false,
        };
      }),
      row.value,
    );
  }
  if (res.other && res.other.value > 0) {
    addPath(
      dimensions.map((_, i) => ({ id: otherID(i), name: "Other", column: i, other: true })),
      res.other.value,
    );
  }

  const palette = dark ? COLORS.dark : COLORS.light;
  const otherColor = dark ? OTHER_COLOR.dark : OTHER_COLOR.light;
  const nodes: SankeyNode[] = [];
  for (let col = 0; col < cols; col++) {
    const list = [...(columns[col]?.values() ?? [])].sort(
      (a, b) => Number(a.other) - Number(b.other) || b.value - a.value,
    );
    // As in the time chart, the largest values in each column get their own
    // color and the rest are gray, so colors in a column are never reused.
    list.forEach((n, i) => {
      nodes.push({ ...n, color: (!n.other && palette[i]) || otherColor });
    });
  }
  return { dimensions, nodes, links: [...links.values()], truncated: res.group_by.length > cols };
}

interface SankeyTooltipParam {
  dataType?: "node" | "edge";
  data?: unknown;
  value?: unknown;
}

/** The tooltip of a node or link: its label and value, with its share. */
export function sankeyTooltipHTML(
  param: unknown,
  data: SankeyData,
  metric: ExploreResult["metric"],
  total: number,
): string {
  const p = param as SankeyTooltipParam;
  const value = typeof p.value === "number" ? p.value : 0;
  const share = total > 0 ? ` (${formatPercent((value / total) * 100)})` : "";
  const amount = `<b>${escapeHTML(formatMetric(metric, value))}</b>${share}`;
  const byID = (id: unknown) => data.nodes.find((n) => n.id === id);
  if (p.dataType === "edge") {
    const l = p.data as Partial<SankeyLink> | undefined;
    const names = [byID(l?.source), byID(l?.target)].map((n) => escapeHTML(n?.name ?? ""));
    return `${names.join(" → ")}<br/>${amount}`;
  }
  const n = byID((p.data as Partial<SankeyNode> | undefined)?.id);
  const dim = data.dimensions[n?.column ?? -1]?.label ?? "";
  return `${escapeHTML(dim)}<br/>${escapeHTML(n?.name ?? "")}: ${amount}`;
}

interface SankeyChartProps {
  result: ExploreResult;
  /** Called with filter texts when a node or link is clicked. */
  onFilter: (conds: string[]) => void;
}

/**
 * Traffic flow between the report's first two or three group-by
 * dimensions. Clicking a node filters by its value; clicking a link filters
 * by both ends.
 */
export function SankeyChart({ result, onFilter }: SankeyChartProps) {
  const dark = useResolvedTheme() === "dark";
  const data = useMemo(() => sankeyData(result, dark), [result, dark]);
  if (!data) {
    return (
      <p className="py-12 text-center text-sm text-muted-foreground">
        A Sankey diagram shows how traffic flows between group-by dimensions. Group by at least two,
        such as internal host and remote AS.
      </p>
    );
  }
  if (data.nodes.length === 0) {
    return <p className="py-12 text-center text-sm text-muted-foreground">No traffic matches.</p>;
  }
  return (
    <>
      {data.truncated && (
        <p className="mb-2 text-sm text-muted-foreground">
          Showing the first {MAX_SANKEY_DIMENSIONS} group-by dimensions:{" "}
          {data.dimensions.map((d) => d.label).join(" → ")}.
        </p>
      )}
      <SankeyCanvas
        data={data}
        metric={result.metric}
        total={result.total.value}
        dark={dark}
        onFilter={onFilter}
      />
    </>
  );
}

function SankeyCanvas({
  data,
  metric,
  total,
  dark,
  onFilter,
}: {
  data: SankeyData;
  metric: ExploreResult["metric"];
  total: number;
  dark: boolean;
  onFilter: (conds: string[]) => void;
}) {
  const el = useRef<HTMLDivElement>(null);
  const inst = useRef<echarts.ECharts | null>(null);
  const filter = useRef(onFilter);
  filter.current = onFilter;

  useEffect(() => {
    if (!el.current) {
      return;
    }
    const c = echarts.init(el.current, undefined, { renderer: "canvas" });
    inst.current = c;
    c.on("click", (params: unknown) => {
      const p = params as SankeyTooltipParam;
      const conds =
        p.dataType === "edge"
          ? ((p.data as SankeyLink | undefined)?.filters ?? [])
          : [(p.data as SankeyNode | undefined)?.filter].filter((f): f is string => !!f);
      if (conds.length > 0) {
        filter.current(conds);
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
    const last = data.dimensions.length - 1;
    c.setOption(
      {
        animation: false,
        backgroundColor: "transparent",
        textStyle: { color: theme.text },
        tooltip: {
          trigger: "item",
          backgroundColor: theme.tooltip.background,
          borderColor: theme.tooltip.border,
          textStyle: { color: theme.tooltip.text },
          formatter: (p: unknown) => sankeyTooltipHTML(p, data, metric, total),
        },
        series: [
          {
            type: "sankey",
            left: 8,
            right: 8,
            top: 8,
            bottom: 8,
            nodeWidth: 14,
            nodeGap: 10,
            draggable: false,
            emphasis: { focus: "adjacency" },
            label: {
              color: theme.text,
              textBorderWidth: 0,
              width: 200,
              overflow: "truncate",
            },
            lineStyle: { color: "source", opacity: dark ? 0.45 : 0.35, curveness: 0.5 },
            data: data.nodes.map((n) => ({
              ...n,
              depth: n.column,
              itemStyle: { color: n.color, borderWidth: 0 },
              label: n.column === last && last > 0 ? { position: "left" } : undefined,
            })),
            links: data.links,
          },
        ],
      },
      { notMerge: true },
    );
  }, [data, metric, total, dark]);

  // Tall enough for the busiest column's labels.
  const busiest = Math.max(
    ...data.dimensions.map((_, i) => data.nodes.filter((n) => n.column === i).length),
  );
  return (
    <div
      ref={el}
      className="w-full"
      style={{ height: Math.max(320, busiest * 24 + 16) }}
      role="img"
      aria-label={`Traffic flow from ${data.dimensions.map((d) => d.label).join(" to ")}. Click a node to filter by it.`}
    />
  );
}
