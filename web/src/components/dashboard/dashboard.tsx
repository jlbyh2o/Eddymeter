import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { InfoIcon, RouterIcon, TriangleAlertIcon } from "lucide-react";
import { seriesColor, TrafficChart } from "@/components/explore/traffic-chart";
import { ReferenceDataNotice } from "@/components/reference-data-notice";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  chartRows,
  DASHBOARD_RANGES,
  type DashboardView,
  deviceExploreSearch,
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

/** How often the widgets refresh. */
const REFRESH_MS = 60_000;

/** Runs a widget's report, refreshing it every minute. */
function useWidget(w: Widget, view: DashboardView) {
  const req = widgetRequest(w, view);
  return useQuery({
    queryKey: ["dashboard", w.id, req],
    queryFn: ({ signal }) => runExplore(req, signal),
    placeholderData: keepPreviousData,
    refetchInterval: REFRESH_MS,
  });
}

const LIST_WIDGETS: WidgetId[] = ["hosts", "services", "remoteAS", "countries"];

/**
 * The home dashboard: internet traffic over time, the top internal hosts,
 * services, remote ASes, and countries, and each device's inbound and
 * outbound totals, for one time range.
 */
export function Dashboard({
  view,
  onViewChange,
}: {
  view: DashboardView;
  onViewChange: (patch: Partial<DashboardView>) => void;
}) {
  const timeZone = useTimeZone();
  const traffic = useWidget(WIDGETS.traffic, view);
  const hosts = useWidget(WIDGETS.hosts, view);
  const services = useWidget(WIDGETS.services, view);
  const remoteAS = useWidget(WIDGETS.remoteAS, view);
  const countries = useWidget(WIDGETS.countries, view);
  const devices = useWidget(WIDGETS.devices, view);
  const lists = { hosts, services, remoteAS, countries };

  // The traffic report is unfiltered, so no flows there means none were
  // counted in the range at all.
  const empty =
    traffic.data !== undefined && !traffic.isPlaceholderData && traffic.data.total.flows === 0;
  const rangeLabel =
    DASHBOARD_RANGES.find((r) => r.value === view.range)?.label.toLowerCase() ?? view.range;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Dashboard</h1>
          <p className="text-sm text-muted-foreground">
            Internet traffic (inbound and outbound)
            {view.includeIgnored && ", and traffic on ignored interfaces,"} for the {rangeLabel}.
            Times are in {timeZone}.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-4">
          <label className="inline-flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={view.includeIgnored}
              onChange={(e) => onViewChange({ includeIgnored: e.target.checked })}
            />
            Include ignored interfaces
          </label>
          <RangePicker value={view.range} onChange={(range) => onViewChange({ range })} />
        </div>
      </div>
      <ReferenceDataNotice />
      {traffic.data && <ReportAlerts result={traffic.data} />}

      {empty ? (
        <EmptyState rangeLabel={rangeLabel} includeIgnored={view.includeIgnored} />
      ) : (
        <>
          <div className="grid gap-4 xl:grid-cols-3">
            <TrafficWidget
              className="xl:col-span-2"
              query={traffic}
              view={view}
              timeZone={timeZone}
            />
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
          </div>
          <div className="grid gap-4 md:grid-cols-2 2xl:grid-cols-4">
            {LIST_WIDGETS.map((id) => {
              const w = WIDGETS[id];
              return (
                <WidgetCard key={id} title={w.title} explore={widgetExploreSearch(w, view)}>
                  <WidgetBody query={lists[id as keyof typeof lists]} skeleton={<ListSkeleton />}>
                    {(res) => (
                      <TopList result={res} itemSearch={(v) => itemExploreSearch(w, view, v)} />
                    )}
                  </WidgetBody>
                </WidgetCard>
              );
            })}
          </div>
        </>
      )}
    </div>
  );
}

function RangePicker({ value, onChange }: { value: string; onChange: (range: string) => void }) {
  const items = DASHBOARD_RANGES.map((r) => ({ value: r.value, label: r.label }));
  return (
    <Select items={items} value={value} onValueChange={(v) => v && onChange(v)}>
      <SelectTrigger aria-label="Time range" className="w-40">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {items.map((i) => (
          <SelectItem key={i.value} value={i.value}>
            {i.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/** Warnings and notices of the (unfiltered) traffic report, as in Explore. */
function ReportAlerts({ result }: { result: ExploreResult }) {
  return (
    <>
      {result.unknown_devices.length > 0 && (
        <Alert>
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
          <Alert key={n.code + n.message}>
            <InfoIcon />
            <AlertDescription>{n.message}</AlertDescription>
          </Alert>
        ))}
    </>
  );
}

/**
 * Traffic over time for each direction in scope (inbound and outbound,
 * and ignored when included), with their totals.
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
  const description = res && (
    <>
      {formatTime(Date.parse(res.from), timeZone)} – {formatTime(Date.parse(res.to), timeZone)}
      {res.resolution === "hourly" && (
        <span title="Long time ranges use hourly traffic totals, so the range is rounded to whole hours.">
          {" "}
          · Hourly data
        </span>
      )}
    </>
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
          const rows = chartRows(result, view);
          if (rows.length === 0) {
            return <NoTraffic />;
          }
          return (
            <>
              <TrafficChart
                className="h-72"
                result={scopedResult(result, view)}
                chart="line"
                timeZone={timeZone}
                onSeriesClick={(i) => {
                  const value = rows[i]?.values[0];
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
              <div className="mt-3 flex flex-wrap gap-x-6 gap-y-1 text-sm">
                {rows.map((row, i) => {
                  const value = row.values[0];
                  if (!value) {
                    return null;
                  }
                  const { label, icon: Icon } = DIRECTION_STYLES[value.value as ScopeDirection];
                  return (
                    <span key={value.value} className="inline-flex items-center gap-1.5">
                      {/* The chart colors its series in this order. */}
                      <Icon
                        className="size-4"
                        style={{ color: seriesColor(i, dark) }}
                        aria-hidden
                      />
                      <ItemLink
                        value={value}
                        search={itemExploreSearch(w, view, value)}
                        className="font-medium"
                      >
                        {label}
                      </ItemLink>
                      <span className="tabular-nums">{formatBytes(row.bytes)}</span>
                      <span className="text-muted-foreground tabular-nums">
                        ({formatBits(row.value)} average)
                      </span>
                    </span>
                  );
                })}
              </div>
              <p className="mt-2 text-xs text-muted-foreground">
                Click a direction to see its internal hosts in Explore, or drag across the chart to
                explore part of the range.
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
          <RouterIcon className="size-5" />
          {approved ? `No flows in the ${rangeLabel}` : "No flows recorded yet"}
        </CardTitle>
        <CardDescription>
          {approved ? (
            <>
              Flowalyzer has no flows to count in this time range
              {includeIgnored ? "" : " (records on ignored interfaces are left out)"}. Check on the
              Devices page that your devices are still sending flows, or pick a longer time range.
            </>
          ) : (
            "The dashboard fills in once a router sends flows to Flowalyzer and an admin approves it. Add a device on the Devices page; its setup helper gives you the commands for your router."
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
