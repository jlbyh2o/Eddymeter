import { cn } from "cn";
import { ArrowDownIcon, ArrowUpIcon } from "lucide-react";
import { Fragment, useMemo, useState } from "react";
import {
  Table,
  TableBody,
  TableCell,
  TableFooter,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type { ExploreResult, GroupValue, ResultRow } from "@/lib/explore";
import { formatBytes, formatMetric, formatPercent, formatSI } from "@/lib/format";
import { useResolvedTheme } from "@/lib/theme";
import { chartSeries, MAX_SERIES } from "./traffic-chart";

type SortKey = "value" | "bytes" | "packets" | "flows" | `dim${number}`;

/** Fields whose values are network identifiers and scan best in monospace. */
function isMonospaceField(field: string | undefined): boolean {
  return field !== undefined && /\.(addr|host|port|mac)$/.test(field);
}

/** Sorts rows by a column; dimension columns sort by label. */
export function sortRows(rows: ResultRow[], key: SortKey, desc: boolean): ResultRow[] {
  const out = rows.map((r, i) => ({ r, i }));
  out.sort((a, b) => {
    let c: number;
    if (key.startsWith("dim")) {
      const d = Number(key.slice(3));
      c = (a.r.values[d]?.label ?? "").localeCompare(b.r.values[d]?.label ?? "", undefined, {
        numeric: true,
      });
    } else {
      const k = key as "value" | "bytes" | "packets" | "flows";
      c = a.r[k] - b.r[k];
    }
    return (desc ? -c : c) || a.i - b.i;
  });
  return out.map((x) => x.r);
}

interface TopTableProps {
  result: ExploreResult;
  /** Called with filter text when a cell is clicked (Alt-click excludes). */
  onFilter: (text: string) => void;
}

/**
 * The top-N table: one row per group, with the metric, its share of the
 * total, and raw counts. Clicking a value adds it as a filter; Alt-click
 * adds its negation.
 */
export function TopTable({ result, onFilter }: TopTableProps) {
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: "value", desc: true });
  const dark = useResolvedTheme() === "dark";
  const colors = useMemo(() => {
    const m = new Map<ResultRow, string>();
    const series = chartSeries(result, dark);
    result.rows.slice(0, MAX_SERIES).forEach((r, i) => {
      m.set(r, series[i]?.color ?? "transparent");
    });
    return m;
  }, [result, dark]);
  // Rows are keyed by their position in the report, which identifies them
  // even when two rows show the same values (one ifIndex on two devices).
  const keys = useMemo(() => new Map(result.rows.map((r, i) => [r, i])), [result]);
  const rows = useMemo(() => sortRows(result.rows, sort.key, sort.desc), [result, sort]);

  const header = (key: SortKey, label: string, numeric = false) => {
    const active = sort.key === key;
    const Icon = sort.desc ? ArrowDownIcon : ArrowUpIcon;
    return (
      <TableHead
        className={numeric ? "text-right" : undefined}
        aria-sort={active ? (sort.desc ? "descending" : "ascending") : "none"}
      >
        <button
          type="button"
          className="inline-flex items-center gap-1 hover:text-foreground"
          onClick={() => setSort({ key, desc: active ? !sort.desc : numeric })}
        >
          {label}
          {active && <Icon className="size-3 text-primary" />}
        </button>
      </TableHead>
    );
  };

  const counts = (r: ResultRow, barColor?: string) => (
    <>
      <TableCell className="text-right font-medium tabular-nums">
        {formatMetric(result.metric, r.value)}
      </TableCell>
      <TableCell className="text-right tabular-nums">
        <div className="inline-flex items-center justify-end gap-2">
          {barColor !== undefined && (
            <span
              aria-hidden="true"
              className="hidden h-1.5 w-14 overflow-hidden rounded-full bg-muted sm:inline-block"
            >
              <span
                className="block h-full rounded-full"
                style={{
                  width: `${Math.min(100, Math.max(0, r.percent))}%`,
                  background: barColor === "transparent" ? "var(--muted-foreground)" : barColor,
                }}
              />
            </span>
          )}
          <span className="w-12 text-right">{formatPercent(r.percent)}</span>
        </div>
      </TableCell>
      <TableCell className="text-right tabular-nums text-muted-foreground">
        {formatBytes(r.bytes)}
      </TableCell>
      <TableCell className="text-right tabular-nums text-muted-foreground">
        {formatSI(r.packets)}
      </TableCell>
      <TableCell className="text-right tabular-nums text-muted-foreground">
        {formatSI(r.flows)}
      </TableCell>
    </>
  );
  const dims = result.group_by.length;

  return (
    <Table>
      <TableHeader className="sticky top-0 z-10">
        <TableRow className="hover:bg-transparent">
          {dims === 0 && <TableHead>Traffic</TableHead>}
          {result.group_by.map((d, i) => (
            <Fragment key={d.field}>{header(`dim${i}`, d.label)}</Fragment>
          ))}
          {header("value", metricHeading(result.metric), true)}
          <TableHead className="text-right">Share</TableHead>
          {header("bytes", "Bytes", true)}
          {header("packets", "Packets", true)}
          {header("flows", "Flows", true)}
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.length === 0 && (
          <TableRow>
            <TableCell colSpan={dims + 5} className="py-8 text-center text-muted-foreground">
              No traffic matches.
            </TableCell>
          </TableRow>
        )}
        {rows.map((r) => {
          const rowColor = colors.get(r) ?? "transparent";
          return (
            <TableRow key={keys.get(r)}>
              {dims === 0 && <TableCell>Total</TableCell>}
              {r.values.map((v, i) => {
                const field = result.group_by[i]?.field;
                return (
                  <TableCell key={field ?? i} className="max-w-72">
                    <div className="flex items-center gap-2">
                      {i === 0 && (
                        <span
                          aria-hidden
                          className="size-2.5 shrink-0 rounded-sm"
                          style={{ background: rowColor }}
                        />
                      )}
                      <ValueCell
                        value={v}
                        monospace={isMonospaceField(field)}
                        onFilter={onFilter}
                      />
                    </div>
                  </TableCell>
                );
              })}
              {counts(r, rowColor)}
            </TableRow>
          );
        })}
      </TableBody>
      {dims > 0 && rows.length > 0 && (
        <TableFooter>
          {result.other && (
            <TableRow>
              <TableCell colSpan={dims} className="text-muted-foreground">
                Other
              </TableCell>
              {counts(result.other)}
            </TableRow>
          )}
          <TableRow>
            <TableCell colSpan={dims} className="font-medium">
              Total
            </TableCell>
            {counts(result.total)}
          </TableRow>
        </TableFooter>
      )}
    </Table>
  );
}

function metricHeading(metric: ExploreResult["metric"]): string {
  switch (metric) {
    case "bps":
      return "Average rate";
    case "bytes":
      return "Bytes";
    case "packets":
      return "Packets";
    case "flows":
      return "Flows";
  }
}

function ValueCell({
  value,
  monospace,
  onFilter,
}: {
  value: GroupValue;
  monospace: boolean;
  onFilter: (text: string) => void;
}) {
  if (!value.filter) {
    return (
      <span className={cn("truncate", monospace && "font-mono text-[13px]")}>{value.label}</span>
    );
  }
  const filter = value.filter;
  return (
    <button
      type="button"
      className={cn(
        "truncate text-left hover:text-primary hover:underline underline-offset-4",
        monospace && "font-mono text-[13px]",
      )}
      title={`Filter: ${filter} (Alt-click to exclude)`}
      onClick={(e) => onFilter(e.altKey && value.exclude ? value.exclude : filter)}
    >
      {value.label}
    </button>
  );
}
