import type { UseQueryResult } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import {
  ArrowDownIcon,
  ArrowUpIcon,
  ArrowUpRightIcon,
  CircleAlertIcon,
  EyeOffIcon,
  type LucideIcon,
} from "lucide-react";
import type * as React from "react";
import { seriesColor } from "@/components/explore/traffic-chart";
import { errorText } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { type DeviceTotals, deviceTotals, type ScopeDirection } from "@/lib/dashboard";
import type { ExploreResult, ExploreSearch, GroupValue, ResultRow } from "@/lib/explore";
import { formatBits, formatBytes, formatPercent } from "@/lib/format";
import { useResolvedTheme } from "@/lib/theme";

/** A widget's frame: a title, an "Open in Explore" link, and its body. */
export function WidgetCard({
  title,
  description,
  explore,
  className,
  children,
}: {
  title: string;
  description?: React.ReactNode;
  /** The Explore view of the whole widget. */
  explore: ExploreSearch;
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <section aria-label={title} className={className}>
      <Card className="h-full shadow-2xs">
        <CardHeader className="pb-1">
          <CardTitle className="text-base">{title}</CardTitle>
          {description && <div className="text-xs text-muted-foreground">{description}</div>}
          <CardAction>
            <Link
              to="/explore"
              search={explore}
              className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            >
              Open in Explore
              <ArrowUpRightIcon className="size-3.5" />
            </Link>
          </CardAction>
        </CardHeader>
        <CardContent className="flex-1">{children}</CardContent>
      </Card>
    </section>
  );
}

/** A placeholder block shown while a widget loads. */
export function Skeleton({ className }: { className?: string }) {
  return <div aria-hidden className={`animate-pulse rounded-md bg-muted ${className ?? ""}`} />;
}

/** Placeholder rows for a list widget. */
export function ListSkeleton({ rows = 6 }: { rows?: number }) {
  return (
    <div className="space-y-3" role="status" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: placeholders have no identity.
        <div key={i} className="space-y-1.5">
          <Skeleton className="h-4 w-3/4" />
          <Skeleton className="h-1.5 w-full" />
        </div>
      ))}
    </div>
  );
}

/**
 * A widget's body for a report query: a skeleton while it loads, an error
 * with a retry button if it failed, and children once it has data.
 */
export function WidgetBody({
  query,
  skeleton,
  children,
}: {
  query: UseQueryResult<ExploreResult>;
  skeleton: React.ReactNode;
  children: (result: ExploreResult) => React.ReactNode;
}) {
  if (query.data) {
    // Data from the previous view is shown, dimmed, until the new arrives.
    return query.isPlaceholderData ? (
      <div className="opacity-50 transition-opacity" aria-busy>
        {children(query.data)}
      </div>
    ) : (
      children(query.data)
    );
  }
  if (query.isError) {
    return (
      <div className="flex flex-col items-start gap-2 text-sm" role="alert">
        <p className="flex items-start gap-2 text-destructive">
          <CircleAlertIcon className="mt-0.5 size-4 shrink-0" />
          {errorText(query.error)}
        </p>
        <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
          Try again
        </Button>
      </div>
    );
  }
  return skeleton;
}

/** The text shown for a widget with no traffic in its time range. */
export function NoTraffic() {
  return <p className="text-sm text-muted-foreground">No traffic in this time range.</p>;
}

/** A share of a total as a thin bar. */
function ShareBar({ percent, color }: { percent: number; color: string }) {
  return (
    <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
      <div
        className="h-full rounded-full transition-[width] duration-300"
        style={{ width: `${Math.min(100, Math.max(0, percent))}%`, background: color }}
      />
    </div>
  );
}

/** A group value as a link to its Explore view, or plain text without one. */
export function ItemLink({
  value,
  search,
  className,
  children,
}: {
  value: GroupValue;
  search: ExploreSearch | undefined;
  className?: string;
  children?: React.ReactNode;
}) {
  const content = children ?? value.label;
  if (!search) {
    return (
      <span className={cn("truncate", className)} title={value.label}>
        {content}
      </span>
    );
  }
  return (
    <Link
      to="/explore"
      search={search}
      className={cn("truncate hover:text-primary hover:underline underline-offset-4", className)}
      title={`Open in Explore: ${value.filter ?? value.label}`}
    >
      {content}
    </Link>
  );
}

function rowTitle(row: ResultRow): string {
  return `${formatBytes(row.bytes)}, ${formatBits(row.value)} on average, ${formatPercent(row.percent)} of the total`;
}

/**
 * A top-N list: each group's friendly name (a link to Explore), its bytes,
 * and its share of the widget's total as a bar.
 */
export function TopList({
  result,
  itemSearch,
  monospace = false,
}: {
  result: ExploreResult;
  /** The Explore view of an item, if it can be opened. */
  itemSearch: (value: GroupValue) => ExploreSearch | undefined;
  /** Style item labels in monospace (e.g. for IP addresses). */
  monospace?: boolean;
}) {
  const dark = useResolvedTheme() === "dark";
  if (result.rows.length === 0) {
    return <NoTraffic />;
  }
  const color = seriesColor(0, dark);
  return (
    <ol className="space-y-1">
      {result.rows.map((row, i) => {
        const value = row.values[0];
        if (!value) {
          return null;
        }
        return (
          <li
            // biome-ignore lint/suspicious/noArrayIndexKey: the report's order identifies rows.
            key={i}
            title={rowTitle(row)}
            className="-mx-2 rounded-lg px-2 py-1.5 transition-colors hover:bg-muted/60"
          >
            <div className="flex items-baseline justify-between gap-3 text-sm">
              <ItemLink
                value={value}
                search={itemSearch(value)}
                className={cn("min-w-0", monospace && "font-mono text-[13px]")}
              />
              <span className="shrink-0 font-medium tabular-nums">{formatBytes(row.bytes)}</span>
            </div>
            <div className="mt-1.5 flex items-center gap-2">
              <ShareBar percent={row.percent} color={color} />
              <span className="w-12 shrink-0 text-right text-xs tabular-nums text-muted-foreground">
                {formatPercent(row.percent)}
              </span>
            </div>
          </li>
        );
      })}
    </ol>
  );
}

/** How each direction the dashboard counts is shown. */
export const DIRECTION_STYLES: Record<
  ScopeDirection,
  { label: string; icon: LucideIcon; color: (dark: boolean) => string }
> = {
  // The colors match the traffic chart, which shows the directions in
  // this order.
  inbound: { label: "Inbound", icon: ArrowDownIcon, color: (dark) => seriesColor(0, dark) },
  outbound: { label: "Outbound", icon: ArrowUpIcon, color: (dark) => seriesColor(1, dark) },
  ignored: { label: "Ignored", icon: EyeOffIcon, color: (dark) => seriesColor(2, dark) },
};

/**
 * Per-device inbound and outbound totals (and ignored, when the view
 * includes it), from a (device, direction) report. Each device has a bar
 * split by direction, scaled to the busiest device.
 */
export function DeviceTotalsList({
  result,
  directions,
  deviceSearch,
}: {
  result: ExploreResult;
  /** The directions to show, in order. */
  directions: ScopeDirection[];
  /** The Explore view of a device, or of one direction of it. */
  deviceSearch: (device: GroupValue, direction?: GroupValue) => ExploreSearch | undefined;
}) {
  const dark = useResolvedTheme() === "dark";
  const devices = deviceTotals(result);
  if (devices.length === 0) {
    return <NoTraffic />;
  }
  const max = Math.max(...devices.map((d) => d.bytes), 1);
  return (
    <div className="space-y-3">
      <ol
        className={cn(
          "grid gap-3",
          devices.length === 1 && "grid-cols-1",
          devices.length === 2 && "grid-cols-1 md:grid-cols-2",
          devices.length >= 3 && "grid-cols-1 md:grid-cols-2 xl:grid-cols-3",
        )}
      >
        {devices.map((d) => (
          <li
            key={d.device.value}
            className="rounded-lg border border-border/70 bg-muted/25 p-3 transition-colors hover:bg-muted/50"
          >
            <div className="flex flex-wrap items-baseline justify-between gap-2 text-sm">
              <ItemLink
                value={d.device}
                search={deviceSearch(d.device)}
                className="min-w-0 font-medium"
              />
              <span className="flex shrink-0 flex-wrap gap-x-3 gap-y-1 text-xs tabular-nums">
                {directions.map((dir) => (
                  <DirectionTotal
                    key={dir}
                    device={d}
                    dir={dir}
                    color={DIRECTION_STYLES[dir].color(dark)}
                    deviceSearch={deviceSearch}
                  />
                ))}
              </span>
            </div>
            <div className="mt-2 flex h-2 overflow-hidden rounded-full bg-muted">
              {directions.map((dir) => (
                <div
                  key={dir}
                  style={{
                    width: `${((d.directions[dir]?.bytes ?? 0) / max) * 100}%`,
                    background: DIRECTION_STYLES[dir].color(dark),
                  }}
                />
              ))}
            </div>
          </li>
        ))}
      </ol>
      {result.other && (
        <p className="text-xs text-muted-foreground">
          Showing the busiest devices; open in Explore to see the rest.
        </p>
      )}
    </div>
  );
}

function DirectionTotal({
  device,
  dir,
  color,
  deviceSearch,
}: {
  device: DeviceTotals;
  dir: ScopeDirection;
  color: string;
  deviceSearch: (device: GroupValue, direction?: GroupValue) => ExploreSearch | undefined;
}) {
  const row = device.directions[dir];
  const { label, icon: Icon } = DIRECTION_STYLES[dir];
  const content = (
    <span className="inline-flex items-center gap-0.5">
      <Icon className="size-3.5" style={{ color }} aria-hidden />
      <span className="sr-only">{label} </span>
      {formatBytes(row?.bytes ?? 0)}
    </span>
  );
  const direction = row?.values[1];
  if (!row || !direction) {
    return <span className="text-muted-foreground">{content}</span>;
  }
  return (
    <span title={`${label}: ${formatBits(row.value)} on average`}>
      <ItemLink value={direction} search={deviceSearch(device.device, direction)}>
        {content}
      </ItemLink>
    </span>
  );
}
