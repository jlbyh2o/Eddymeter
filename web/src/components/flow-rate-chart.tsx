import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent } from "echarts/components";
import * as echarts from "echarts/core";
import { CanvasRenderer } from "echarts/renderers";
import { useEffect, useRef } from "react";
import { CHART_THEMES, escapeHTML, seriesColor } from "@/components/explore/traffic-chart";
import type { FlowRatePoint } from "@/lib/device-health";
import { formatRate } from "@/lib/devices";
import { formatTime } from "@/lib/format";
import { useResolvedTheme } from "@/lib/theme";

echarts.use([LineChart, GridComponent, TooltipComponent, CanvasRenderer]);

/** A device's stored flow records per second over the last day. */
export function FlowRateChart({ points, timeZone }: { points: FlowRatePoint[]; timeZone: string }) {
  const dark = useResolvedTheme() === "dark";
  const el = useRef<HTMLDivElement>(null);
  const inst = useRef<echarts.ECharts | null>(null);

  useEffect(() => {
    if (!el.current) {
      return;
    }
    const c = echarts.init(el.current, undefined, { renderer: "canvas" });
    inst.current = c;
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
    const color = seriesColor(0, dark);
    c.setOption(
      {
        animation: false,
        backgroundColor: "transparent",
        textStyle: { color: theme.text },
        grid: { left: 8, right: 16, top: 12, bottom: 8, containLabel: true },
        tooltip: {
          trigger: "axis",
          axisPointer: { type: "line", lineStyle: { color: theme.pointer } },
          backgroundColor: theme.tooltip.background,
          borderColor: theme.tooltip.border,
          textStyle: { color: theme.tooltip.text },
          formatter: (params: unknown) => {
            const p = (Array.isArray(params) ? params[0] : params) as {
              value?: [number, number];
            };
            if (!p?.value) {
              return "";
            }
            return `${escapeHTML(formatTime(p.value[0], timeZone))}<br/><b>${escapeHTML(formatRate(p.value[1]))}</b> flows`;
          },
        },
        xAxis: {
          type: "time",
          axisLine: { lineStyle: { color: theme.grid } },
          axisLabel: {
            color: theme.text,
            hideOverlap: true,
            formatter: (v: number) => formatTime(v, timeZone, false),
          },
          splitLine: { show: false },
        },
        yAxis: {
          type: "value",
          minInterval: 0.1,
          axisLabel: { color: theme.text, formatter: (v: number) => formatRate(v) },
          splitLine: { lineStyle: { color: theme.grid } },
        },
        series: [
          {
            name: "Flows",
            type: "line",
            showSymbol: false,
            lineStyle: { width: 2, color },
            itemStyle: { color },
            areaStyle: { color, opacity: 0.15 },
            data: points.map((p) => [Date.parse(p.time), p.flows_per_second]),
          },
        ],
      },
      { notMerge: true },
    );
  }, [points, timeZone, dark]);

  return (
    <div
      ref={el}
      className="h-40 w-full"
      role="img"
      aria-label="Flow records per second over the last 24 hours"
    />
  );
}
