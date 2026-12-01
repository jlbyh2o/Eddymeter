import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import {
  ActivityIcon,
  ArrowUpRightIcon,
  InfoIcon,
  RouterIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { useCallback, useId, useState } from "react";
import { seriesColor, TrafficChart } from "@/components/explore/traffic-chart";
import { PageContainer, PageHeader } from "@/components/page-layout";
import { ReferenceDataNotice } from "@/components/reference-data-notice";
import { RefreshControl } from "@/components/refresh-control";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  chartRows,
  DASHBOARD_RANGES,
  type DashboardView,
  deviceExploreSearch,
  deviceTotals,
  itemExploreSearch,
  type ScopeDirection,
  scopeDirections,
  scopedResult,
  WIDGETS,
  type Widget,
  type WidgetId,
  widgetExploreSearch,
  widgetRequest,
} from "@/lib/dashboard";
import { devicesQueryOptions } from "@/lib/devices";
import { type ExploreResult, runExplore } from "@/lib/explore";
import { formatBits, formatBytes, formatTime } from "@/lib/format";
import { useTimeZone } from "@/lib/settings";
import { useResolvedTheme } from "@/lib/theme";
import {
  DeviceTotalsList,
  DIRECTION_STYLES,
  ItemLink,
  ListSkeleton,
  NoTraffic,
  Skeleton,
  TopList,
  WidgetBody,
  WidgetCard,
} from "./widgets";

/** How often the widgets refresh when live mode is active. */
const REFRESH_MS = 60_000;

/** Runs a widget's report, refreshing it every minute unless paused. */
function useWidget(w: Widget, view: DashboardView, autoRefresh: boolean) {
  const req = widgetRequest(w, view);
  return useQuery({
    queryKey: ["dashboard", w.id, req],
    queryFn: ({ signal }) => runExplore(req, signal),
    placeholderData: keepPreviousData,
    refetchInterval: autoRefresh ? REFRESH_MS : false,
  });
}

const LIST_WIDGETS: WidgetId[] = ["hosts", "services", "remoteAS", "countries"];

/**
 * The home dashboard: KPI summary strip, internet traffic over time,
 * per-device totals, and the top internal hosts, services, remote ASes,
 * and countries for one time range.
 */
export function Dashboard({
  view,
  onViewChange,
}: {
  view: DashboardView;
  onViewChange: (patch: Partial<DashboardView>) => void;
}) {
  const queryClient = useQueryClient();
  const timeZone = useTimeZone();
  const includeIgnoredId = useId();
  const [autoRefresh, setAutoRefresh] = useState(true);

  const traffic = useWidget(WIDGETS.traffic, view, autoRefresh);
  const hosts = useWidget(WIDGETS.hosts, view, autoRefresh);
  const services = useWidget(WIDGETS.services, view, autoRefresh);
  const remoteAS = useWidget(WIDGETS.remoteAS, view, autoRefresh);
  const countries = useWidget(WIDGETS.countries, view, autoRefresh);
  const devices = useWidget(WIDGETS.devices, view, autoRefresh);
  const lists = { hosts, services, remoteAS, countries };

  const anyFetching =
    traffic.isFetching ||
    hosts.isFetching ||
    services.isFetching ||
    remoteAS.isFetching ||
    countries.isFetching ||
    devices.isFetching;

  const refreshAll = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ["dashboard"] });
  }, [queryClient]);

  // The traffic report is unfiltered, so no flows there means none were
  // counted in the range at all.
  const empty =
    traffic.data !== undefined && !traffic.isPlaceholderData && traffic.data.total.flows === 0;
  const rangeLabel =
    DASHBOARD_RANGES.find((r) => r.value === view.range)?.label.toLowerCase() ?? view.range;

  return (
    <PageContainer className="space-y-5">
      <PageHeader
        title="Dashboard"
        description={
          <>
            Internet traffic (inbound and outbound)
            {view.includeIgnored && ", and traffic on ignored interfaces,"} for the {rangeLabel}.
            Times are in {timeZone}.
          </>
        }
        actions={
          <div className="flex flex-wrap items-center gap-2.5">
            <RangeBar value={view.range} onChange={(range) => onViewChange({ range })} />
            <RefreshControl
              fetching={anyFetching}
              autoRefresh={autoRefresh}
              onRefresh={refreshAll}
              onToggleAutoRefresh={() => setAutoRefresh((v) => !v)}
            />
          </div>
        }
      />

      <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
        <label
          htmlFor={includeIgnoredId}
          className="inline-flex cursor-pointer items-center gap-2 text-muted-foreground hover:text-foreground"
        >
          <Checkbox
            id={includeIgnoredId}
            checked={view.includeIgnored}
            onChange={(e) => onViewChange({ includeIgnored: e.target.checked })}
          />
          <span>Include ignored interfaces</span>
        </label>
      </div>

      <ReferenceDataNotice />
      {traffic.data && <ReportAlerts result={traffic.data} />}

      {empty ? (
        <EmptyState rangeLabel={rangeLabel} includeIgnored={view.includeIgnored} />
      ) : (
        <>
          <KpiStrip traffic={traffic} devices={devices} view={view} rangeLabel={rangeLabel} />

          <TrafficWidget query={traffic} view={view} timeZone={timeZone} />

          <WidgetCard
            title={WIDGETS.devices.title}
            description={
              view.includeIgnored
                ? "Inbound, outbound, and ignored bytes per device"
                : "Inbound and outbound bytes per device"
            }
            explore={widgetExploreSearch(WIDGETS.devices, view)}
          >
            <WidgetBody query={devices} skeleton={<ListSkeleton rows={3} />}>
              {(res) => (
                <DeviceTotalsList
                  result={res}
                  directions={scopeDirections(view)}
                  deviceSearch={(d, dir) => deviceExploreSearch(view, d, dir)}
                />
              )}
            </WidgetBody>
          </WidgetCard>

          <div className="grid gap-4 md:grid-cols-2 2xl:grid-cols-4">
            {LIST_WIDGETS.map((id) => {
              const w = WIDGETS[id];
              return (
                <WidgetCard key={id} title={w.title} explore={widgetExploreSearch(w, view)}>
                  <WidgetBody query={lists[id as keyof typeof lists]} skeleton={<ListSkeleton />}>
                    {(res) => (
                      <TopList
                        result={res}
                        monospace={id === "hosts"}
                        itemSearch={(v) => itemExploreSearch(w, view, v)}
                      />
                    )}
                  </WidgetBody>
                </WidgetCard>
              );
            })}
          </div>
        </>
      )}
    </PageContainer>
  );
}

/** One-click segmented bar for the dashboard's relative time ranges. */
function RangeBar({ value, onChange }: { value: string; onChange: (range: string) => void }) {
  return (
    <fieldset
      className="inline-flex items-center rounded-lg border bg-card p-0.5 shadow-2xs"
      aria-label="Time range"
    >
      <legend className="sr-only">Time range</legend>
      {DASHBOARD_RANGES.map((r) => {
        const active = value === r.value;
        return (
          <button
            key={r.value}
            type="button"
            aria-pressed={active}
            title={r.label}
            onClick={() => onChange(r.value)}
            className={cn(
              "rounded-md px-2.5 py-1 text-xs font-medium transition-colors",
              active
                ? "bg-primary text-primary-foreground shadow-2xs"
                : "text-muted-foreground hover:bg-muted hover:text-foreground",
            )}
          >
            {r.value}
          </button>
        );
      })}
    </fieldset>
  );
}

/** Headline summary KPI cards derived from the dashboard's traffic and device reports. */
function KpiStrip({
  traffic,
  devices,
  view,
  rangeLabel,
}: {
  traffic: ReturnType<typeof useWidget>;
  devices: ReturnType<typeof useWidget>;
  view: DashboardView;
  rangeLabel: string;
}) {
  const dark = useResolvedTheme() === "dark";
  const rows = traffic.data ? chartRows(traffic.data, view) : [];
  // Ignored interfaces carry no internet traffic, so they stay out of the total.
  const internet = rows.filter((r) => r.values[0]?.value !== "ignored");
  const totalBytes = internet.reduce((sum, r) => sum + r.bytes, 0);
  const totalRate = internet.reduce((sum, r) => sum + r.value, 0);
  const deviceCount = devices.data ? deviceTotals(devices.data).length : undefined;
  const loading = !traffic.data && !traffic.isError;
  const hasIgnored = rows.some((r) => r.values[0]?.value === "ignored");

  const directionRow = (dir: ScopeDirection) => {
    const idx = rows.findIndex((r) => r.values[0]?.value === dir);
    return idx >= 0 ? { row: rows[idx], color: seriesColor(idx, dark) } : undefined;
  };

  const inbound = directionRow("inbound");
  const outbound = directionRow("outbound");
  const ignored = directionRow("ignored");

  return (
    <div
      className={cn("grid gap-3 sm:grid-cols-2", hasIgnored ? "lg:grid-cols-5" : "lg:grid-cols-4")}
    >
      <Card size="sm" className="shadow-2xs">
        <CardContent className="space-y-1">
          <div className="flex items-center justify-between text-xs font-medium text-muted-foreground">
            <span>Total internet traffic</span>
            <ActivityIcon className="size-3.5 text-primary" aria-hidden="true" />
          </div>
          {loading ? (
            <Skeleton className="h-7 w-24" />
          ) : (
            <div className="text-2xl font-semibold tracking-tight tabular-nums">
              {formatBytes(totalBytes)}
            </div>
          )}
          <div className="text-xs text-muted-foreground tabular-nums">
            {loading ? (
              <Skeleton className="h-3.5 w-32" />
            ) : (
              `${formatBits(totalRate)} avg · ${rangeLabel}`
            )}
          </div>
        </CardContent>
      </Card>

      <DirectionKpiCard
        dir="inbound"
        entry={inbound}
        view={view}
        loading={loading}
        color={DIRECTION_STYLES.inbound.color(dark)}
      />

      <DirectionKpiCard
        dir="outbound"
        entry={outbound}
        view={view}
        loading={loading}
        color={DIRECTION_STYLES.outbound.color(dark)}
      />

      {hasIgnored && (
        <DirectionKpiCard
          dir="ignored"
          entry={ignored}
          view={view}
          loading={loading}
          color={DIRECTION_STYLES.ignored.color(dark)}
        />
      )}

      <Card size="sm" className="shadow-2xs">
        <CardContent className="space-y-1">
          <div className="flex items-center justify-between text-xs font-medium text-muted-foreground">
            <span>Reporting devices</span>
            <RouterIcon className="size-3.5 text-muted-foreground" aria-hidden="true" />
          </div>
          {deviceCount === undefined ? (
            <Skeleton className="h-7 w-16" />
          ) : (
            <div className="text-2xl font-semibold tracking-tight tabular-nums">{deviceCount}</div>
          )}
          <div className="text-xs text-muted-foreground">
            <Link
              to="/devices"
              className="inline-flex items-center gap-0.5 hover:text-primary hover:underline underline-offset-4"
            >
              Manage devices
              <ArrowUpRightIcon className="size-3" />
            </Link>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

function DirectionKpiCard({
  dir,
  entry,
  view,
  loading,
  color,
}: {
  dir: ScopeDirection;
  entry: { row: ReturnType<typeof chartRows>[number] | undefined; color: string } | undefined;
  view: DashboardView;
  loading: boolean;
  color: string;
}) {
  const { label, icon: Icon } = DIRECTION_STYLES[dir];
  const row = entry?.row;
  const value = row?.values[0];
  const search = value ? itemExploreSearch(WIDGETS.traffic, view, value) : undefined;
  return (
    <Card size="sm" className="shadow-2xs">
      <CardContent className="space-y-1">
        <div className="flex items-center justify-between text-xs font-medium text-muted-foreground">
          <span className="inline-flex items-center gap-1.5">
            <span
              className="size-2 shrink-0 rounded-full"
              style={{ background: entry?.color ?? color }}
              aria-hidden="true"
            />
            {value ? (
              <ItemLink value={value} search={search} className="text-foreground">
                {label}
              </ItemLink>
            ) : (
              <span>{label}</span>
            )}
          </span>
          <Icon className="size-3.5" style={{ color: entry?.color ?? color }} aria-hidden="true" />
        </div>
        {loading ? (
          <Skeleton className="h-7 w-24" />
        ) : (
          <div className="text-2xl font-semibold tracking-tight tabular-nums">
            {formatBytes(row?.bytes ?? 0)}
          </div>
        )}
        <div className="text-xs text-muted-foreground tabular-nums">
          {loading ? <Skeleton className="h-3.5 w-28" /> : `${formatBits(row?.value ?? 0)} average`}
        </div>
      </CardContent>
    </Card>
  );
}

/** Warnings and notices of the (unfiltered) traffic report, as in Explore. */
function ReportAlerts({ result }: { result: ExploreResult }) {
  return (
    <>
      {result.unknown_devices.length > 0 && (
        <Alert variant="warning">
          <TriangleAlertIcon />
          <AlertTitle>Totals may be wrong until every interface has a role</AlertTitle>
          <AlertDescription>
            Some traffic is on interfaces without a WAN, LAN, or ignore role, so it isn't counted as
            inbound or outbound. Set the roles on{" "}
            {result.unknown_devices.map((d, i) => (
              <span key={d.id}>
                {i > 0 && ", "}
                <Link to="/devices/$deviceId" params={{ deviceId: String(d.id) }}>
                  {d.name}
                </Link>
              </span>
            ))}
            .
          </AlertDescription>
        </Alert>
      )}
      {result.notices
        .filter((n) => n.code !== "unknown_roles")
        .map((n) => (
          <Alert key={n.code + n.message} variant="info">
            <InfoIcon />
            <AlertDescription>{n.message}</AlertDescription>
          </Alert>
        ))}
    </>
  );
}

/**
 * Traffic over time for each direction in scope (inbound and outbound,
 * and ignored when included), with brush-to-zoom into Explore.
 */
function TrafficWidget({
  query,
  view,
  timeZone,
  className,
}: {
  query: ReturnType<typeof useWidget>;
  view: DashboardView;
  timeZone: string;
  className?: string;
}) {
  const navigate = useNavigate();
  const dark = useResolvedTheme() === "dark";
  const w = WIDGETS.traffic;
  const res = query.data;
  const rows = res ? chartRows(res, view) : [];
  const description = res && (
    <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
      <span>
        {formatTime(Date.parse(res.from), timeZone)} – {formatTime(Date.parse(res.to), timeZone)}
        {res.resolution === "hourly" && (
          <span title="Long time ranges use hourly traffic totals, so the range is rounded to whole hours.">
            {" "}
            · Hourly data
          </span>
        )}
      </span>
      {rows.length > 0 && (
        <span className="inline-flex flex-wrap items-center gap-3">
          {rows.map((row, i) => {
            const value = row.values[0];
            if (!value) {
              return null;
            }
            const { label } = DIRECTION_STYLES[value.value as ScopeDirection];
            return (
              <span key={value.value} className="inline-flex items-center gap-1.5 text-foreground">
                <span
                  className="size-2 rounded-full"
                  style={{ background: seriesColor(i, dark) }}
                  aria-hidden="true"
                />
                {label}
              </span>
            );
          })}
        </span>
      )}
    </span>
  );
  return (
    <WidgetCard
      className={className}
      title={w.title}
      description={description}
      explore={widgetExploreSearch(w, view)}
    >
      <WidgetBody query={query} skeleton={<Skeleton className="h-72 w-full" />}>
        {(result) => {
          const chartDataRows = chartRows(result, view);
          if (chartDataRows.length === 0) {
            return <NoTraffic />;
          }
          return (
            <>
              <TrafficChart
                className="h-72"
                result={scopedResult(result, view)}
                chart="line"
                timeZone={timeZone}
                showLegend={false}
                onSeriesClick={(i) => {
                  const value = chartDataRows[i]?.values[0];
                  const search = value && itemExploreSearch(w, view, value);
                  if (search) {
                    void navigate({ to: "/explore", search });
                  }
                }}
                onZoom={(from, to) =>
                  void navigate({
                    to: "/explore",
                    search: {
                      ...widgetExploreSearch(w, view),
                      r: undefined,
                      from: new Date(from).toISOString(),
                      to: new Date(to).toISOString(),
                    },
                  })
                }
              />
              <p className="mt-2 text-xs text-muted-foreground">
                Drag across the chart to zoom in, or click a direction to open its internal hosts in
                Explore.
              </p>
            </>
          );
        }}
      </WidgetBody>
    </WidgetCard>
  );
}

/**
 * Shown instead of the widgets when no flows were recorded in the range:
 * points to Devices, where routers are added with the setup helper.
 */
function EmptyState({
  rangeLabel,
  includeIgnored,
}: {
  rangeLabel: string;
  includeIgnored: boolean;
}) {
  const devices = useQuery(devicesQueryOptions);
  const approved = devices.data?.some((d) => d.status === "approved") ?? false;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <RouterIcon className="size-5 text-primary" />
          {approved ? `No flows in the ${rangeLabel}` : "No flows recorded yet"}
        </CardTitle>
        <CardDescription>
          {approved ? (
            <>
              Eddymeter has no flows to count in this time range
              {includeIgnored ? "" : " (records on ignored interfaces are left out)"}. Check on the
              Devices page that your devices are still sending flows, or pick a longer time range.
            </>
          ) : (
            "The dashboard fills in once a router sends flows to Eddymeter and an admin approves it. Add a device on the Devices page; its setup helper gives you the commands for your router."
          )}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <Link to="/devices" className={buttonVariants()}>
          Go to Devices
        </Link>
      </CardContent>
    </Card>
  );
}
