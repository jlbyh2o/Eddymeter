import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { ExploreResult, GroupValue, ResultRow } from "@/lib/explore";
import {
  SankeyChart,
  type SankeyData,
  sankeyData,
  sankeyLayout,
  sankeyNodeLabel,
  sankeyTooltipHTML,
  type TextMeasure,
} from "./sankey-chart";

// jsdom has no canvas: record what the component gives ECharts instead.
const chart = vi.hoisted(() => ({
  handlers: {} as Record<string, (p: unknown) => void>,
  option: undefined as unknown,
}));
vi.mock("echarts/core", () => ({
  use: () => {},
  // Six pixels per character, so tests can see where names are cut.
  format: {
    getTextRect: (text: string) => ({ width: text.length * 6 }),
    truncateText: (text: string, width: number) =>
      text.length * 6 > width ? `${text.slice(0, Math.floor(width / 6) - 1)}…` : text,
  },
  init: () => ({
    on: (event: string, fn: (p: unknown) => void) => {
      chart.handlers[event] = fn;
    },
    setOption: (o: unknown) => {
      chart.option = o;
    },
    resize: () => {},
    dispose: () => {},
  }),
}));
vi.stubGlobal(
  "ResizeObserver",
  class {
    observe() {}
    disconnect() {}
  },
);

const DIMS = [
  { field: "src.addr", label: "Source address" },
  { field: "dst.addr", label: "Destination address" },
  { field: "service", label: "Service" },
  { field: "remote.as", label: "Remote AS" },
];

function gv(field: string, value: string, label = value): GroupValue {
  return { value, label, filter: `${field} = ${value}` };
}

function row(values: GroupValue[], value: number): ResultRow {
  return { values, bytes: value, packets: 1, flows: 1, value, percent: 0, series: [] };
}

function result(dims: number | typeof DIMS, rows: ResultRow[], other?: number): ExploreResult {
  const total = rows.reduce((s, r) => s + r.value, other ?? 0);
  return {
    from: "2026-11-30T10:00:00Z",
    to: "2026-11-30T11:00:00Z",
    step: 60,
    resolution: "raw",
    metric: "bytes",
    group_by: typeof dims === "number" ? DIMS.slice(0, dims) : dims,
    times: [],
    rows,
    other: other === undefined ? undefined : { ...row([], other), other: true },
    total: row([], total),
    include_ignored: false,
    unknown_devices: [],
    notices: [],
  };
}

const A = "10.0.0.1";
const B = "10.0.0.2";

describe("sankeyData", () => {
  it("needs at least two dimensions", () => {
    expect(sankeyData(result(1, [row([gv("src.addr", A)], 5)]))).toBeNull();
    expect(sankeyData(result(0, []))).toBeNull();
  });

  it("keeps the same value in two columns apart, so there are no cycles", () => {
    const data = sankeyData(
      result(2, [
        row([gv("src.addr", A), gv("dst.addr", B)], 30),
        row([gv("src.addr", B), gv("dst.addr", A)], 20),
      ]),
    );
    expect(data?.nodes.map((n) => [n.id, n.name, n.column, n.value])).toEqual([
      ["0=10.0.0.1", A, 0, 30],
      ["0=10.0.0.2", B, 0, 20],
      ["1=10.0.0.2", B, 1, 30],
      ["1=10.0.0.1", A, 1, 20],
    ]);
    expect(data?.links).toEqual([
      {
        source: "0=10.0.0.1",
        target: "1=10.0.0.2",
        value: 30,
        filters: [`src.addr = ${A}`, `dst.addr = ${B}`],
      },
      {
        source: "0=10.0.0.2",
        target: "1=10.0.0.1",
        value: 20,
        filters: [`src.addr = ${B}`, `dst.addr = ${A}`],
      },
    ]);
    for (const l of data?.links ?? []) {
      const col = (id: string) => data?.nodes.find((n) => n.id === id)?.column ?? -1;
      expect(col(l.target)).toBe(col(l.source) + 1);
    }
    expect(data?.truncated).toBe(false);
  });

  it("sums duplicate links over the third column and folds the rest into Other", () => {
    const https = gv("service", "443", "443 (HTTPS)");
    const dns = gv("service", "53", "53 (DNS)");
    const data = sankeyData(
      result(
        [DIMS[0], DIMS[2], DIMS[3]].filter((d) => d !== undefined),
        [
          row([gv("src.addr", A), https, gv("remote.as", "13335", "AS13335 Cloudflare")], 40),
          row([gv("src.addr", A), https, gv("remote.as", "15169", "AS15169 Google")], 25),
          row([gv("src.addr", B), dns, gv("remote.as", "13335", "AS13335 Cloudflare")], 10),
          // A value that can't be a filter.
          row([{ value: "x", label: "Deleted label" }, dns, gv("remote.as", "15169")], 0),
        ],
        7,
      ),
    );
    expect(data?.dimensions.map((d) => d.field)).toEqual(["src.addr", "service", "remote.as"]);
    const link = (s: string, t: string) =>
      data?.links.find((l) => l.source === s && l.target === t)?.value;
    // A sends HTTPS to two ASes: one link of 65.
    expect(link("0=10.0.0.1", "1=443")).toBe(65);
    expect(link("1=443", "2=13335")).toBe(40);
    expect(link("1=53", "2=13335")).toBe(10);
    // Other is a node per column, last in each.
    expect(link("0#other", "1#other")).toBe(7);
    expect(link("1#other", "2#other")).toBe(7);
    const others = data?.nodes.filter((n) => n.other) ?? [];
    expect(others.map((n) => [n.id, n.name, n.filter, n.value])).toEqual([
      ["0#other", "Other", undefined, 7],
      ["1#other", "Other", undefined, 7],
      ["2#other", "Other", undefined, 7],
    ]);
    expect(new Set(others.map((n) => n.color)).size).toBe(1);
    expect(data?.links.find((l) => l.source === "0#other")?.filters).toEqual([]);
    // Zero-value rows add nothing.
    expect(data?.nodes.some((n) => n.name === "Deleted label")).toBe(false);
    // Middle nodes carry what flows through them.
    expect(data?.nodes.find((n) => n.id === "1=443")?.value).toBe(65);
    const col2 = data?.nodes.filter((n) => n.column === 2).map((n) => n.id);
    expect(col2).toEqual(["2=13335", "2=15169", "2#other"]);
  });

  it("colors the largest values of each column and grays the rest", () => {
    const rows = Array.from({ length: 10 }, (_, i) =>
      row([gv("src.addr", `10.0.0.${i}`), gv("dst.addr", B)], 100 - i),
    );
    const data = sankeyData(result(2, rows));
    const col0 = data?.nodes.filter((n) => n.column === 0).map((n) => n.color) ?? [];
    expect(col0).toHaveLength(10);
    expect(new Set(col0.slice(0, 8)).size).toBe(8);
    expect(col0[8]).toBe(col0[9]);
    expect(col0.slice(0, 8)).not.toContain(col0[8]);
  });

  it("uses the first three of more dimensions", () => {
    const data = sankeyData(
      result(4, [
        row([gv("src.addr", A), gv("dst.addr", B), gv("service", "443"), gv("remote.as", "1")], 3),
        row([gv("src.addr", A), gv("dst.addr", B), gv("service", "443"), gv("remote.as", "2")], 4),
      ]),
    );
    expect(data?.truncated).toBe(true);
    expect(data?.dimensions).toHaveLength(3);
    expect(data?.links).toHaveLength(2);
    expect(data?.links.every((l) => l.value === 7)).toBe(true);
    expect(data?.nodes.some((n) => n.column === 3)).toBe(false);
  });
});

describe("sankeyTooltipHTML", () => {
  const data = sankeyData(
    result(2, [row([gv("src.addr", A, "<b>host</b>"), gv("dst.addr", B)], 1500)], 500),
  );
  if (!data) {
    throw new Error("no data");
  }

  it("shows a node's dimension, label, value, and share", () => {
    const html = sankeyTooltipHTML(
      { dataType: "node", data: data.nodes[0], value: 1500 },
      data,
      "bytes",
      2000,
    );
    expect(html).toBe("Source address<br/>&lt;b&gt;host&lt;/b&gt;: <b>1.50 kB</b> (75.0%)");
  });

  it("shows a link's ends", () => {
    const html = sankeyTooltipHTML(
      { dataType: "edge", data: data.links[0], value: 1500 },
      data,
      "bps",
      2000,
    );
    expect(html).toContain(`&lt;b&gt;host&lt;/b&gt; → ${B}<br/>`);
    expect(html).toContain("(75.0%)");
  });
});

// One pixel per character.
const measure: TextMeasure = {
  width: (text) => text.length,
  truncate: (text, width) => (text.length > width ? `${text.slice(0, width - 1)}…` : text),
};

describe("sankeyLayout", () => {
  const node = (column: number, name: string, value = 1) => ({ column, name, value });
  const dims = (...labels: string[]) => labels.map((label) => ({ field: label, label }));

  it("fits each outer margin to its longest label or heading", () => {
    const layout = sankeyLayout(
      1000,
      {
        dimensions: dims("IP version", "Service", "Remote AS"),
        nodes: [node(0, "IPv4", 9), node(0, "IPv6"), node(2, "AS15169 Google LLC")],
      } as Pick<SankeyData, "dimensions" | "nodes">,
      10,
      measure,
    );
    // "IP version" (10) is longer than "IPv4" plus " 90.0%" (10): 10 + 4 + 6.
    expect(layout.left).toBe(20);
    // "AS15169 Google LLC" (18) + " 10.0%" (6) + 4 + 6.
    expect(layout.right).toBe(34);
    // The middle node is halfway: 20 + (1000 - 20 - 34 - 14) / 2 = 486.
    expect(layout.middleX).toBe(486 + 14 + 6);
    expect(layout.middleWidth).toBe(220);
  });

  it("caps the margins on long labels", () => {
    const long = "x".repeat(500);
    const data = {
      dimensions: dims("A", "B"),
      nodes: [node(0, long), node(1, long)],
    } as Pick<SankeyData, "dimensions" | "nodes">;
    expect(sankeyLayout(1400, data, 1, measure).left).toBe(260 + 6);
    expect(sankeyLayout(300, data, 1, measure).right).toBe(80 + 6);
  });
});

describe("sankeyNodeLabel", () => {
  it("shows the name and its share", () => {
    expect(sankeyNodeLabel({ name: "IPv6", value: 250 }, 1000, 200, measure)).toBe(
      "IPv6 {share|25.0%}",
    );
    expect(sankeyNodeLabel({ name: "Other", value: 0.5 }, 1000, 200, measure)).toBe(
      "Other {share|<0.1%}",
    );
  });

  it("cuts long names but keeps room for the share", () => {
    const name = "AS15169 Google LLC".repeat(4);
    // 30 less " 50.0%" (6) leaves 24 for the name.
    expect(sankeyNodeLabel({ name, value: 1 }, 2, 30, measure)).toBe(
      `${name.slice(0, 23)}… {share|50.0%}`,
    );
  });

  it("leaves out the share without a total", () => {
    expect(sankeyNodeLabel({ name: "TCP", value: 0 }, 0, 200, measure)).toBe("TCP");
  });
});

describe("SankeyChart", () => {
  it("asks for a second dimension", () => {
    render(<SankeyChart result={result(1, [row([gv("src.addr", A)], 5)])} onFilter={() => {}} />);
    expect(screen.getByText(/Group by at least two/)).toBeInTheDocument();
  });

  it("says when there is no traffic", () => {
    render(<SankeyChart result={result(2, [])} onFilter={() => {}} />);
    expect(screen.getByText("No traffic matches.")).toBeInTheDocument();
  });

  it("says when it uses only the first three dimensions", () => {
    const values = [
      gv("src.addr", A),
      gv("dst.addr", B),
      gv("service", "443"),
      gv("remote.as", "1"),
    ];
    render(<SankeyChart result={result(4, [row(values, 3)])} onFilter={() => {}} />);
    expect(
      screen.getByText(
        /first 3 group-by dimensions: Source address → Destination address → Service/,
      ),
    ).toBeInTheDocument();
  });

  it("labels nodes with their names and columns with their dimensions", () => {
    const dims = [
      { field: "ip.version", label: "IP version" },
      { field: "service", label: "Service" },
      { field: "remote.as", label: "Remote AS" },
    ];
    const r = result(
      dims,
      [
        row(
          [
            { value: "6", label: "IPv6", filter: "ip.version = 6" },
            gv("service", "443", "443 (HTTPS)"),
            gv("remote.as", "15169", "AS15169 Google LLC"),
          ],
          75,
        ),
      ],
      25,
    );
    render(<SankeyChart result={r} onFilter={() => {}} />);
    type Label = { position: string; formatter: () => string; backgroundColor?: string };
    const option = chart.option as {
      series: { left: number; right: number; data: { id: string; label: Label }[] }[];
    };
    const series = option.series[0];
    const labels = Object.fromEntries(
      (series?.data ?? []).map((n) => [n.id, { ...n.label, text: n.label.formatter() }]),
    );
    expect(labels["0=6"]?.text).toBe("IPv6 {share|75.0%}");
    expect(labels["1=443"]?.text).toBe("443 (HTTPS) {share|75.0%}");
    expect(labels["2=15169"]?.text).toBe("AS15169 Google LLC {share|75.0%}");
    expect(labels["0#other"]?.text).toBe("Other {share|25.0%}");
    // The outer columns' labels sit outside the bands; the middle one's has
    // a background.
    expect(labels["0=6"]?.position).toBe("left");
    expect(labels["2=15169"]?.position).toBe("right");
    expect(labels["0=6"]?.backgroundColor).toBeUndefined();
    expect(labels["1=443"]?.backgroundColor).toBeDefined();
    // At 6px a character: "Other 25.0%" (66) + 4 + 6, and
    // "AS15169 Google LLC 75.0%" (144) + 4 + 6.
    expect(series?.left).toBe(76);
    expect(series?.right).toBe(154);
    const headings = screen.getByTestId("sankey-headings");
    expect([...headings.children].map((h) => h.textContent)).toEqual([
      "IP version",
      "Service",
      "Remote AS",
    ]);
  });

  it("filters by a clicked node or both ends of a clicked link", () => {
    const onFilter = vi.fn();
    const r = result(2, [row([gv("src.addr", A), gv("dst.addr", B)], 3)], 1);
    render(<SankeyChart result={r} onFilter={onFilter} />);
    const data = sankeyData(r);
    const click = chart.handlers.click;
    click?.({ dataType: "node", data: data?.nodes[0] });
    expect(onFilter).toHaveBeenLastCalledWith([`src.addr = ${A}`]);
    click?.({ dataType: "edge", data: data?.links[0] });
    expect(onFilter).toHaveBeenLastCalledWith([`src.addr = ${A}`, `dst.addr = ${B}`]);
    // Other has no filter.
    onFilter.mockClear();
    click?.({ dataType: "node", data: data?.nodes.find((n) => n.other) });
    click?.({ dataType: "edge", data: data?.links.find((l) => l.source === "0#other") });
    expect(onFilter).not.toHaveBeenCalled();
    // Ids are unique, which ECharts needs.
    const option = chart.option as { series: { data: { id: string }[] }[] };
    const ids = option.series[0]?.data.map((n) => n.id) ?? [];
    expect(new Set(ids).size).toBe(ids.length);
  });
});
