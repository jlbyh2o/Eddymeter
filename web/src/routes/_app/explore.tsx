import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { DownloadIcon, InfoIcon, TriangleAlertIcon } from "lucide-react";
import { useCallback, useEffect, useId, useState } from "react";
import {
  ChartTypeToggle,
  GroupByPicker,
  LimitPicker,
  MetricPicker,
  TimeRangePicker,
} from "@/components/explore/controls";
import { ExportMenu, rawExportMessage } from "@/components/explore/export-menu";
import { FilterBar } from "@/components/explore/filter-bar";
import { SankeyChart } from "@/components/explore/sankey-chart";
import { TopTable } from "@/components/explore/top-table";
import { TrafficChart } from "@/components/explore/traffic-chart";
import { ViewsMenu } from "@/components/explore/views-menu";
import { errorText, FormError } from "@/components/form-error";
import { PageContainer, PageHeader, TableCard } from "@/components/page-layout";
import { ReferenceDataNotice } from "@/components/reference-data-notice";
import { RefreshControl } from "@/components/refresh-control";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  addCondition,
  addConditions,
  DIRECTION_FILTERS,
  type ExploreView,
  fieldsQueryOptions,
  parseFilterQueryOptions,
  rangeRequest,
  runExplore,
  searchFromView,
  selectedDirections,
  validateExploreSearch,
  viewFromSearch,
  withDirections,
} from "@/lib/explore";
import { type ExportSource, flowsExportURL, type RawExportSize } from "@/lib/export";
import { formatTime } from "@/lib/format";
import { useTimeZone } from "@/lib/settings";

export const Route = createFileRoute("/_app/explore")({
  validateSearch: validateExploreSearch,
  component: ExplorePage,
});

/** How often a report over a relative range refreshes. */
const REFRESH_MS = 60_000;

function ExplorePage() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const view = viewFromSearch(search);
  const includeIgnoredId = useId();
  const [autoRefresh, setAutoRefresh] = useState(true);

  const setView = useCallback(
    (patch: Partial<ExploreView>, replace = false) => {
      void navigate({
        search: (prev) => {
          const current = validateExploreSearch(prev as Record<string, unknown>);
          const next = searchFromView({ ...viewFromSearch(current), ...patch });
          // Stay on the saved view the page was opened from.
          return current.view === undefined ? next : { ...next, view: current.view };
        },
        replace,
      });
    },
    [navigate],
  );

  const timeZone = useTimeZone();
  const catalog = useQuery(fieldsQueryOptions);
  const parsed = useQuery({
    ...parseFilterQueryOptions(view.filter),
    placeholderData: keepPreviousData,
  });
  const current = parsed.data && !parsed.isPlaceholderData ? parsed.data : undefined;

  // Keep the URL's filter in canonical form.
  useEffect(() => {
    if (current?.valid && current.canonical !== view.filter) {
      setView({ filter: current.canonical }, true);
    }
  }, [current, view.filter, setView]);

  const range = rangeRequest(view);
  const isRelativeRange = Boolean(range.range);
  const report = useQuery({
    queryKey: [
      "explore",
      range,
      current?.canonical,
      view.groupBy,
      view.metric,
      view.limit,
      view.includeIgnored,
    ],
    queryFn: ({ signal }) =>
      runExplore(
        {
          ...range,
          ast: current?.ast ?? null,
          group_by: view.groupBy,
          metric: view.metric,
          limit: view.limit,
          include_ignored: view.includeIgnored,
        },
        signal,
      ),
    enabled: current?.valid === true,
    placeholderData: keepPreviousData,
    refetchInterval: isRelativeRange && autoRefresh ? REFRESH_MS : false,
  });

  const { refetch } = report;
  const handleRefresh = useCallback(() => {
    void refetch();
  }, [refetch]);

  const builder = current?.builder ?? null;
  const directions = selectedDirections(builder).join(",");
  const addFilter = (cond: string) => setView({ filter: addCondition(view.filter, builder, cond) });
  const addFilters = (conds: string[]) =>
    setView({ filter: addConditions(view.filter, builder, conds) });
  const sankey = view.chart === "sankey";
  // Don't show an earlier filter's report under a filter with errors.
  const result = current?.valid === false ? undefined : report.data;
  // Export what is on screen, once it matches the current view.
  const exportSource: ExportSource | undefined =
    result && current?.valid && !report.isPlaceholderData
      ? { result, filter: current.canonical, limit: view.limit }
      : undefined;
  // The last export's outcome, shown while the view is the one exported.
  const [lastExport, setLastExport] = useState<{
    url: string;
    size?: RawExportSize;
    error?: string;
  }>();
  const exportShown =
    lastExport && exportSource && flowsExportURL(exportSource) === lastExport.url
      ? lastExport
      : undefined;

  return (
    <PageContainer className="space-y-4">
      <PageHeader
        title="Explore"
        description={`Who is using the network, and for what. Times are in ${timeZone}.`}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <ViewsMenu
              search={search}
              onNavigate={(next, replace) => void navigate({ search: next, replace })}
            />
            <TimeRangePicker
              key={`${view.from ?? ""}${view.to ?? ""}${view.range}`}
              view={view}
              timeZone={timeZone}
              onChange={(p) => setView(p)}
            />
            <RefreshControl
              fetching={report.isFetching}
              autoRefresh={autoRefresh}
              showAutoToggle={isRelativeRange}
              onRefresh={handleRefresh}
              onToggleAutoRefresh={() => setAutoRefresh((v) => !v)}
            />
          </div>
        }
      />

      <ReferenceDataNotice />

      {/* Consolidated query workbench */}
      <Card size="sm" className="shadow-2xs">
        <CardContent className="space-y-3">
          <FilterBar
            text={view.filter}
            parsed={current}
            catalog={catalog.data}
            onChange={(filter) => setView({ filter })}
          />

          <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border/60 pt-2.5">
            <fieldset
              className="inline-flex flex-wrap rounded-lg border bg-muted/50 p-0.5"
              disabled={!builder}
            >
              <legend className="sr-only">Direction</legend>
              {DIRECTION_FILTERS.map((d) => {
                const active = [...d.values].sort().join(",") === directions;
                return (
                  <button
                    key={d.label}
                    type="button"
                    aria-pressed={active}
                    className={cn(
                      "rounded-md px-2.5 py-0.5 text-xs font-medium transition-colors",
                      active
                        ? "bg-card text-foreground shadow-2xs"
                        : "text-muted-foreground hover:text-foreground",
                    )}
                    onClick={() =>
                      builder && setView({ filter: withDirections(builder, d.values) })
                    }
                  >
                    {d.label}
                  </button>
                );
              })}
            </fieldset>

            <GroupByPicker
              catalog={catalog.data}
              value={view.groupBy}
              onChange={(groupBy) => setView({ groupBy })}
            />

            <label
              htmlFor={includeIgnoredId}
              className="ml-auto inline-flex cursor-pointer items-center gap-2 text-xs text-muted-foreground hover:text-foreground"
            >
              <Checkbox
                id={includeIgnoredId}
                checked={view.includeIgnored}
                onChange={(e) => setView({ includeIgnored: e.target.checked })}
              />
              <span>Include ignored interfaces</span>
            </label>
          </div>
        </CardContent>
      </Card>

      <FormError message={exportShown?.error} />
      {exportShown?.size && (
        <Alert variant="info">
          <DownloadIcon />
          <AlertDescription>{rawExportMessage(exportShown.size)}</AlertDescription>
        </Alert>
      )}

      {current && !current.valid && view.filter !== "" && (
        <p className="text-sm text-muted-foreground">Fix the filter to see traffic.</p>
      )}
      <FormError message={errorText(parsed.error ?? report.error)} />

      {result && result.unknown_devices.length > 0 && (
        <Alert variant="warning">
          <TriangleAlertIcon />
          <AlertTitle>Totals may be wrong until every interface has a role</AlertTitle>
          <AlertDescription>
            Some traffic is on interfaces without a WAN, LAN, or ignore role, so its direction is
            unknown. Set the roles on{" "}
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
      {result?.notices
        .filter((n) => n.code !== "unknown_roles")
        .map((n) => (
          <Alert key={n.code + n.message} variant="info">
            <InfoIcon />
            <AlertDescription>{n.message}</AlertDescription>
          </Alert>
        ))}

      {result && (
        <>
          <Card className="shadow-2xs">
            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-3 border-b border-border/60 pb-3">
              <div className="min-w-0">
                <CardTitle className="flex flex-wrap items-baseline gap-x-2 text-base">
                  <span>{sankey ? "Traffic flow" : "Traffic over time"}</span>
                  <span className="text-xs font-normal text-muted-foreground">
                    {formatTime(Date.parse(result.from), timeZone)} –{" "}
                    {formatTime(Date.parse(result.to), timeZone)}
                    {result.resolution === "hourly" && (
                      <span title="Long and older time ranges use hourly traffic totals, so the range is rounded to whole hours.">
                        {" "}
                        · Hourly data
                      </span>
                    )}
                    {report.isFetching && " · updating…"}
                  </span>
                </CardTitle>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                {view.from && view.to && (
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => setView({ from: undefined, to: undefined })}
                  >
                    Back to {view.range}
                  </Button>
                )}
                <MetricPicker value={view.metric} onChange={(metric) => setView({ metric })} />
                <LimitPicker value={view.limit} onChange={(limit) => setView({ limit })} />
                <ChartTypeToggle value={view.chart} onChange={(chart) => setView({ chart })} />
                <ExportMenu
                  source={exportSource}
                  onExport={(size) =>
                    exportSource && setLastExport({ url: flowsExportURL(exportSource), size })
                  }
                  onError={(error) =>
                    exportSource && setLastExport({ url: flowsExportURL(exportSource), error })
                  }
                />
              </div>
            </CardHeader>
            <CardContent>
              {sankey ? (
                <SankeyChart result={result} onFilter={addFilters} />
              ) : (
                <TrafficChart
                  result={result}
                  chart={view.chart}
                  timeZone={timeZone}
                  onZoom={(from, to) =>
                    setView({ from: new Date(from).toISOString(), to: new Date(to).toISOString() })
                  }
                />
              )}
              <p className="mt-2 text-xs text-muted-foreground">
                {sankey
                  ? "Click a node to filter by it, or a band to filter by the values at both of its ends."
                  : "Drag across the chart to zoom in."}{" "}
                Click a value in the table to filter by it; Alt-click to exclude it.
              </p>
            </CardContent>
          </Card>

          <TableCard className="shadow-2xs">
            <TopTable result={result} onFilter={addFilter} />
          </TableCard>
        </>
      )}
    </PageContainer>
  );
}
