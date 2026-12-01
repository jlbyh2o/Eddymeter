import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { DownloadIcon, InfoIcon, TriangleAlertIcon } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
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
import { ReferenceDataNotice } from "@/components/reference-data-notice";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
    refetchInterval: range.range ? REFRESH_MS : false,
  });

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
    <div className="space-y-4">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Explore</h1>
          <p className="text-sm text-muted-foreground">
            Who is using the network, and for what. Times are in {timeZone}.
          </p>
        </div>
        <div className="flex flex-wrap items-start gap-2">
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
        </div>
      </div>
      <ReferenceDataNotice />

      <FilterBar
        text={view.filter}
        parsed={current}
        catalog={catalog.data}
        onChange={(filter) => setView({ filter })}
      />

      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <fieldset className="inline-flex flex-wrap rounded-lg border p-0.5" disabled={!builder}>
          <legend className="sr-only">Direction</legend>
          {DIRECTION_FILTERS.map((d) => {
            const active = [...d.values].sort().join(",") === directions;
            return (
              <button
                key={d.label}
                type="button"
                aria-pressed={active}
                className={`rounded-md px-2 py-0.5 text-sm ${active ? "bg-muted font-medium" : "text-muted-foreground hover:text-foreground"}`}
                onClick={() => builder && setView({ filter: withDirections(builder, d.values) })}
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
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <MetricPicker value={view.metric} onChange={(metric) => setView({ metric })} />
        <LimitPicker value={view.limit} onChange={(limit) => setView({ limit })} />
        <ChartTypeToggle value={view.chart} onChange={(chart) => setView({ chart })} />
        <label className="ml-auto inline-flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={view.includeIgnored}
            onChange={(e) => setView({ includeIgnored: e.target.checked })}
          />
          Include ignored interfaces
        </label>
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
      <FormError message={exportShown?.error} />
      {exportShown?.size && (
        <Alert>
          <DownloadIcon />
          <AlertDescription>{rawExportMessage(exportShown.size)}</AlertDescription>
        </Alert>
      )}

      {current && !current.valid && view.filter !== "" && (
        <p className="text-sm text-muted-foreground">Fix the filter to see traffic.</p>
      )}
      <FormError message={errorText(parsed.error ?? report.error)} />

      {result && result.unknown_devices.length > 0 && (
        <Alert>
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
          <Alert key={n.code + n.message}>
            <InfoIcon />
            <AlertDescription>{n.message}</AlertDescription>
          </Alert>
        ))}

      {result && (
        <>
          <Card>
            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
              <CardTitle className="text-base">
                {sankey ? "Traffic flow" : "Traffic over time"}
                <span className="ml-2 text-sm font-normal text-muted-foreground">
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
              {view.from && view.to && (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => setView({ from: undefined, to: undefined })}
                >
                  Back to {view.range}
                </Button>
              )}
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
          <Card>
            <CardContent>
              <TopTable result={result} onFilter={addFilter} />
            </CardContent>
          </Card>
        </>
      )}
    </div>
  );
}
