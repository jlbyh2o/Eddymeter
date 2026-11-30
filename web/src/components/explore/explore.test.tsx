import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { ExploreResult, ParsedFilter, ResultRow } from "@/lib/explore";
import { FilterBar } from "./filter-bar";
import { sortRows, TopTable } from "./top-table";
import { chartSeries, MAX_SERIES, tooltipHTML } from "./traffic-chart";

function row(label: string, bytes: number, filter?: string): ResultRow {
  return {
    values: [{ value: label, label, filter, exclude: filter?.replace(" = ", " != ") }],
    bytes,
    packets: 1,
    flows: 1,
    value: bytes,
    percent: 0,
    series: [bytes, 0],
  };
}

function result(rows: ResultRow[], other?: ResultRow): ExploreResult {
  const total = rows.reduce((s, r) => s + r.bytes, other?.bytes ?? 0);
  return {
    from: "2026-11-30T10:00:00Z",
    to: "2026-11-30T10:02:00Z",
    step: 60,
    resolution: "raw",
    metric: "bytes",
    group_by: [{ field: "internal.host", label: "Internal host" }],
    times: [0, 60_000],
    rows,
    other,
    total: { ...row("", total), values: [] },
    include_ignored: false,
    unknown_devices: [],
    notices: [],
  };
}

describe("chartSeries", () => {
  it("colors the top rows and folds the rest into Other", () => {
    const rows = Array.from({ length: 10 }, (_, i) => row(`h${i}`, 100 - i));
    const series = chartSeries(result(rows, row("", 5)));
    expect(series).toHaveLength(MAX_SERIES + 1);
    expect(new Set(series.slice(0, MAX_SERIES).map((s) => s.color)).size).toBe(MAX_SERIES);
    const other = series[MAX_SERIES];
    expect(other?.name).toBe("Other");
    // Rows 9 and 10 plus Other.
    expect(other?.data[0]).toBe(92 + 91 + 5);
  });

  it("has no Other when everything fits", () => {
    expect(chartSeries(result([row("a", 1)])).map((s) => s.name)).toEqual(["a"]);
  });
});

describe("tooltipHTML", () => {
  it("escapes names and formats values in the time zone", () => {
    const html = tooltipHTML(
      [{ marker: "*", seriesName: "AS1 <script>", value: [Date.UTC(2026, 6, 1, 18, 30), 1500] }],
      "bytes",
      "UTC",
    );
    expect(html).toContain("AS1 &lt;script&gt;");
    expect(html).toContain("1.50 kB");
    expect(html).toMatch(/18:30|6:30/);
  });
});

describe("TopTable", () => {
  it("sorts rows", () => {
    const rows = [row("b", 1), row("a", 3), row("c", 2)];
    expect(sortRows(rows, "value", true).map((r) => r.values[0]?.label)).toEqual(["a", "c", "b"]);
    expect(sortRows(rows, "dim0", false).map((r) => r.values[0]?.label)).toEqual(["a", "b", "c"]);
  });

  it("adds a filter when a value is clicked, and excludes it with Alt", () => {
    const onFilter = vi.fn();
    render(
      <TopTable
        result={result([row("10.0.20.15", 10, "internal.host = 10.0.20.15")])}
        onFilter={onFilter}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "10.0.20.15" }));
    expect(onFilter).toHaveBeenLastCalledWith("internal.host = 10.0.20.15");
    fireEvent.click(screen.getByRole("button", { name: "10.0.20.15" }), { altKey: true });
    expect(onFilter).toHaveBeenLastCalledWith("internal.host != 10.0.20.15");
    expect(screen.getByText("Total")).toBeInTheDocument();
  });
});

describe("FilterBar", () => {
  const parsed: ParsedFilter = {
    ast: {},
    canonical: "direction = outbound and (service = https or service = dns)",
    valid: true,
    problems: [],
    fields_used: ["direction", "service"],
    needs_raw: false,
    builder: [
      {
        kind: "chip",
        text: "direction = outbound",
        chip: {
          field: "direction",
          field_label: "Direction",
          op: "=",
          op_label: "is",
          values: [{ text: "outbound", label: "outbound" }],
          text: "direction = outbound",
        },
      },
      {
        kind: "or",
        text: "(service = https or service = dns)",
        chips: ["https", "dns"].map((s) => ({
          field: "service",
          field_label: "Service",
          op: "=" as const,
          op_label: "is",
          values: [{ text: s, label: s }],
          text: `service = ${s}`,
        })),
      },
    ],
  };

  function renderBar(onChange: (t: string) => void) {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <FilterBar
          text={parsed.canonical}
          parsed={parsed}
          catalog={undefined}
          onChange={onChange}
        />
      </QueryClientProvider>,
    );
  }

  it("shows chips and OR groups", () => {
    renderBar(() => {});
    expect(screen.getByText("Direction")).toBeInTheDocument();
    expect(screen.getAllByText("Service")).toHaveLength(2);
    expect(screen.getAllByText("or").length).toBeGreaterThan(0);
  });

  it("removes a chip from an OR group", () => {
    const onChange = vi.fn();
    renderBar(onChange);
    const remove = screen.getAllByRole("button", { name: "Remove filter" });
    // The chips are: direction, https, dns.
    fireEvent.click(remove[2] as HTMLElement);
    expect(onChange).toHaveBeenCalledWith("direction = outbound and service = https");
    fireEvent.click(remove[0] as HTMLElement);
    expect(onChange).toHaveBeenLastCalledWith("(service = https or service = dns)");
  });

  it("switches to text mode with the same filter", () => {
    renderBar(() => {});
    fireEvent.click(screen.getByRole("button", { name: /Text/ }));
    expect(screen.getByRole("textbox", { name: "Filter" })).toHaveValue(parsed.canonical);
  });
});
