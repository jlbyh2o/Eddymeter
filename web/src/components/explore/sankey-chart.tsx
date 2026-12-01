import { SankeyChart as EChartsSankey } from "echarts/charts";
import { TooltipComponent } from "echarts/components";
import * as echarts from "echarts/core";
import { CanvasRenderer } from "echarts/renderers";
import { type CSSProperties, useEffect, useMemo, useRef, useState } from "react";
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

/** The width of a node bar, in pixels. */
const NODE_WIDTH = 14;
/** The space between a node and its label, in pixels. */
const LABEL_DISTANCE = 6;
/** The horizontal padding inside a middle-column label's background. */
const LABEL_PADDING = 4;
/** Fonts for measuring labels (ECharts' default family) and headings. */
const NAME_FONT = "12px sans-serif";
const SHARE_FONT = "11px sans-serif";
const HEADING_FONT = "500 12px sans-serif";

/** Measures and cuts text, as the chart will draw it. */
export interface TextMeasure {
  width: (text: string, font: string) => number;
  /** Cuts text to fit width, ending it with an ellipsis. */
  truncate: (text: string, width: number, font: string) => string;
}

export interface SankeyLayout {
  /** The series' left and right margins, which hold the outer labels. */
  left: number;
  right: number;
  /** Where a middle column's labels start, and how wide they may be. */
  middleX: number;
  middleWidth: number;
}

/** A node's share of the total, shown after its name; "" without a total. */
function shareText(node: Pick<SankeyNode, "value">, total: number): string {
  return total > 0 ? formatPercent((node.value / total) * 100) : "";
}

/**
 * Where the labels go in a chart this wide. The first column's labels sit
 * left of its nodes and the last column's right of them, in margins outside
 * the bands, each as wide as its longest label or heading up to a limit. A
 * middle column's labels sit in the gap to its right.
 */
export function sankeyLayout(
  width: number,
  data: Pick<SankeyData, "dimensions" | "nodes">,
  total: number,
  measure: TextMeasure,
): SankeyLayout {
  const cols = data.dimensions.length;
  const max = Math.round(Math.min(260, Math.max(80, width * 0.22)));
  const natural = (col: number) => {
    const heading = measure.width(data.dimensions[col]?.label ?? "", HEADING_FONT);
    const labels = data.nodes
      .filter((n) => n.column === col)
      .map((n) => {
        const share = shareText(n, total);
        return (
          measure.width(n.name, NAME_FONT) + (share ? measure.width(` ${share}`, SHARE_FONT) : 0)
        );
      });
    // A little slack for the HTML headings' font and rounding.
    return Math.min(max, Math.ceil(Math.max(heading, ...labels)) + 4);
  };
  const left = natural(0) + LABEL_DISTANCE;
  const right = natural(cols - 1) + LABEL_DISTANCE;
  const step = (width - left - right - NODE_WIDTH) / Math.max(1, cols - 1);
  return {
    left,
    right,
    middleX: Math.round(left + step + NODE_WIDTH + LABEL_DISTANCE),
    middleWidth: Math.round(Math.max(40, Math.min(max, step - NODE_WIDTH - 2 * LABEL_DISTANCE))),
  };
}

/**
 * A node's label: its name, cut to fit maxWidth, then its share of the
 * total in the "share" rich-text style.
 */
export function sankeyNodeLabel(
  node: Pick<SankeyNode, "name" | "value">,
  total: number,
  maxWidth: number,
  measure: TextMeasure,
): string {
  const share = shareText(node, total);
  if (!share) {
    return measure.truncate(node.name, maxWidth, NAME_FONT);
  }
  const room = Math.max(0, maxWidth - measure.width(` ${share}`, SHARE_FONT));
  return `${measure.truncate(node.name, room, NAME_FONT)} {share|${share}}`;
}

/** Measures text with ECharts, the way it draws labels. */
const echartsMeasure: TextMeasure = {
  width: (text, font) => echarts.format.getTextRect(text, font).width,
  truncate: (text, width, font) => echarts.format.truncateText(text, width, font, "…", {}),
};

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
  // jsdom and a hidden tab have no width; lay out for a typical one.
  const [width, setWidth] = useState(0);
  const layout = useMemo(
    () => sankeyLayout(width || 960, data, total, echartsMeasure),
    [width, data, total],
  );

  useEffect(() => {
    const div = el.current;
    if (!div) {
      return;
    }
    setWidth(div.clientWidth);
    const c = echarts.init(div, undefined, { renderer: "canvas" });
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
    const resize = new ResizeObserver(() => {
      c.resize();
      setWidth(div.clientWidth);
    });
    resize.observe(div);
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
    // The outer columns' labels sit in the margins, clear of the bands. A
    // middle column's sit over the bands, on a background to stay legible.
    const nodeLabel = (column: number) => {
      if (column === 0) {
        return { position: "left", maxWidth: layout.left - LABEL_DISTANCE };
      }
      if (column === last) {
        return { position: "right", maxWidth: layout.right - LABEL_DISTANCE };
      }
      return {
        position: "right",
        maxWidth: layout.middleWidth - 2 * LABEL_PADDING,
        backgroundColor: theme.surface,
        padding: [2, LABEL_PADDING],
        borderRadius: 3,
      };
    };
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
            left: layout.left,
            right: layout.right,
            top: 8,
            bottom: 8,
            nodeWidth: NODE_WIDTH,
            nodeGap: 12,
            draggable: false,
            emphasis: { focus: "adjacency" },
            label: {
              color: theme.tooltip.text,
              fontSize: 12,
              textBorderWidth: 0,
              distance: LABEL_DISTANCE,
              rich: { share: { color: theme.text, fontSize: 11 } },
            },
            // Small nodes sit close together: drop labels that would collide.
            labelLayout: { hideOverlap: true },
            lineStyle: { color: "source", opacity: dark ? 0.45 : 0.35, curveness: 0.5 },
            data: data.nodes.map((n) => {
              const { maxWidth, ...label } = nodeLabel(n.column);
              return {
                ...n,
                depth: n.column,
                itemStyle: { color: n.color, borderWidth: 0 },
                // ECharts' default label is the node's id; show its name.
                label: {
                  ...label,
                  formatter: () => sankeyNodeLabel(n, total, maxWidth, echartsMeasure),
                },
              };
            }),
            links: data.links,
          },
        ],
      },
      { notMerge: true },
    );
  }, [data, metric, total, dark, layout]);

  // Tall enough for the busiest column's labels.
  const busiest = Math.max(
    ...data.dimensions.map((_, i) => data.nodes.filter((n) => n.column === i).length),
  );
  return (
    <>
      <SankeyHeadings dimensions={data.dimensions} layout={layout} />
      <div
        ref={el}
        className="w-full"
        style={{ height: Math.max(320, busiest * 28 + 16) }}
        role="img"
        aria-label={`Traffic flow from ${data.dimensions.map((d) => d.label).join(" to ")}. Click a node to filter by it.`}
      />
    </>
  );
}

/** Each column's dimension, above its labels. */
function SankeyHeadings({
  dimensions,
  layout,
}: {
  dimensions: SankeyData["dimensions"];
  layout: SankeyLayout;
}) {
  const last = dimensions.length - 1;
  const style = (i: number): CSSProperties => {
    if (i === 0) {
      return { left: 0, width: layout.left - LABEL_DISTANCE, textAlign: "right" };
    }
    if (i === last) {
      return { right: 0, width: layout.right - LABEL_DISTANCE };
    }
    return { left: layout.middleX, width: layout.middleWidth };
  };
  return (
    <div className="relative h-5" data-testid="sankey-headings">
      {dimensions.map((d, i) => (
        <span
          key={d.field}
          className="absolute top-0 truncate text-xs font-medium text-muted-foreground"
          style={style(i)}
          title={d.label}
        >
          {d.label}
        </span>
      ))}
    </div>
  );
}
