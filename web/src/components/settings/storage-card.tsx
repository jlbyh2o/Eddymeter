import { useQuery } from "@tanstack/react-query";
import { TriangleAlertIcon } from "lucide-react";
import { errorText } from "@/components/form-error";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatBytes } from "@/lib/format";
import {
  diskReserve,
  flowDataBytes,
  growthBasis,
  lowFreeSpace,
  projectionFits,
  projectStorage,
  type StorageReport,
  storageQueryOptions,
} from "@/lib/storage";

interface StorageCardProps {
  /** The retention being edited, or null while it isn't a valid number. */
  flowDays: number | null;
  hourlyDays: number | null;
}

/**
 * Shows the disk space flow data uses, how fast it grows, and the free
 * space, with a projection for the retention being edited. For admins.
 */
export function StorageCard({ flowDays, hourlyDays }: StorageCardProps) {
  const query = useQuery(storageQueryOptions);
  const report = query.data;
  return (
    <Card id="storage" className="scroll-mt-4" role="region" aria-label="Storage">
      <CardHeader>
        <CardTitle>Storage</CardTitle>
        <CardDescription>
          The disk space flow data uses, and an estimate of what the retention above needs at the
          current flow rate. Leave room to spare: traffic grows, and ClickHouse needs free space to
          merge data.
        </CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4 text-sm">
        {query.error ? (
          <p className="text-destructive">{errorText(query.error)}</p>
        ) : !report ? (
          <p className="text-muted-foreground">Measuring disk use…</p>
        ) : (
          <>
            <Usage report={report} />
            <Estimate report={report} flowDays={flowDays} hourlyDays={hourlyDays} />
            {report.disk && lowFreeSpace(report.disk) && (
              <Alert className="border-amber-500/50 text-amber-800 dark:text-amber-300">
                <TriangleAlertIcon />
                <AlertDescription>
                  The ClickHouse disk is almost full: less than 10% or 5 GB is free. Shorten the
                  retention or add disk space.
                </AlertDescription>
              </Alert>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

function Usage({ report }: { report: StorageReport }) {
  const rows: [string, string][] = [
    [
      "Flow records",
      `${formatBytes(report.flows.bytes)} (${report.flows.rows.toLocaleString("en-US")} records)`,
    ],
    [
      "Hourly totals",
      `${formatBytes(report.hourly.bytes)} (${report.hourly.rows.toLocaleString("en-US")} rows)`,
    ],
  ];
  if (report.other_clickhouse_bytes > 0) {
    rows.push(["Other ClickHouse tables", formatBytes(report.other_clickhouse_bytes)]);
  }
  if (report.postgres_bytes !== null) {
    rows.push(["PostgreSQL database", formatBytes(report.postgres_bytes)]);
  }
  const disk = report.disk;
  rows.push([
    "Free on the ClickHouse disk",
    disk
      ? `${formatBytes(disk.free_bytes)} of ${formatBytes(disk.total_bytes)} (${Math.floor((disk.free_bytes / disk.total_bytes) * 100)}%)`
      : "Unknown",
  ]);
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1">
      {rows.map(([label, value]) => (
        <div key={label} className="contents">
          <dt className="text-muted-foreground">{label}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Estimate({ report, flowDays, hourlyDays }: { report: StorageReport } & StorageCardProps) {
  const growth = report.growth;
  if (growth.method === "none") {
    return (
      <p className="text-muted-foreground">
        {report.flows.rows === 0
          ? "An estimate of the disk space the retention needs appears here once flows arrive."
          : "Flows are arriving. An estimate of the disk space the retention needs appears here after about an hour."}
      </p>
    );
  }
  const disk = report.disk;
  const p =
    flowDays !== null && hourlyDays !== null
      ? projectStorage(growth, flowDays, hourlyDays, flowDataBytes(report))
      : null;
  const exceeds = p !== null && disk !== null && !projectionFits(p, disk);
  return (
    <div className="grid gap-2">
      <p>
        Flow data grows by about{" "}
        {formatBytes(growth.flow_bytes_per_day + growth.hourly_bytes_per_day)} a day:{" "}
        {formatBytes(growth.flow_bytes_per_day)} of flow records and{" "}
        {formatBytes(growth.hourly_bytes_per_day)} of hourly totals.{" "}
        <span className="text-muted-foreground">{growthBasis(growth)}</span>
      </p>
      {p === null ? (
        <p className="text-muted-foreground">Enter the retention to see an estimate.</p>
      ) : (
        <p>
          With this retention, flow data will need about{" "}
          <strong className="font-medium">{formatBytes(p.total_bytes)}</strong>:{" "}
          {formatBytes(p.flow_bytes)} for flow records and {formatBytes(p.hourly_bytes)} for hourly
          totals, which can stay up to a month longer than the retention because they are deleted a
          month at a time.{" "}
          {disk &&
            !exceeds &&
            (p.additional_bytes > 0
              ? `That is ${formatBytes(p.additional_bytes)} more than now, and ${formatBytes(disk.free_bytes)} is free.`
              : "That is no more than flow data uses now.")}
        </p>
      )}
      {exceeds && p && disk && (
        <Alert variant="destructive">
          <TriangleAlertIcon />
          <AlertDescription>
            That is {formatBytes(p.additional_bytes)} more than now, but{" "}
            {formatBytes(disk.free_bytes)} is free and {formatBytes(diskReserve(disk))} of it should
            stay free. Shorten the retention or add disk space.
          </AlertDescription>
        </Alert>
      )}
    </div>
  );
}
