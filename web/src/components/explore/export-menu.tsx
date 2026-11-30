import { useQuery } from "@tanstack/react-query";
import { ChevronDownIcon, DownloadIcon } from "lucide-react";
import { errorText } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  type ExportSource,
  flowsExportURL,
  formatCount,
  formatRecords,
  type RawExportSize,
  rawExportSize,
  startExport,
  summaryExportURL,
} from "@/lib/export";
import { settingsQueryOptions } from "@/lib/settings";

/** The default raw export row cap, used until the settings load. */
const DEFAULT_ROW_CAP = 1_000_000;

interface ExportMenuProps {
  /** The report on screen; undefined while there is none to export. */
  source?: ExportSource;
  /** Called when a download starts; size is set for a raw export. */
  onExport?: (size?: RawExportSize) => void;
  /** Called with a message if the server rejects an export. */
  onError?: (message: string) => void;
}

/** The Explore page's Export menu: the table as shown, or raw flow records. */
export function ExportMenu({ source, onExport, onError }: ExportMenuProps) {
  const settings = useQuery(settingsQueryOptions);
  const rowCap = settings.data?.settings.export.raw_row_cap ?? DEFAULT_ROW_CAP;
  const size = source ? rawExportSize(source.result, rowCap) : undefined;
  const start = (url: string, raw?: RawExportSize) => {
    startExport(url).then(
      () => onExport?.(raw),
      (e: unknown) => onError?.(errorText(e) ?? "The export failed."),
    );
  };

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={<Button variant="outline" size="sm" disabled={!source} />}
        aria-label="Export"
      >
        <DownloadIcon data-icon="inline-start" />
        Export
        <ChevronDownIcon data-icon="inline-end" />
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-72">
        <DropdownMenuGroup>
          <DropdownMenuLabel>Download as CSV</DropdownMenuLabel>
          <DropdownMenuItem
            onClick={() => source && start(summaryExportURL(source))}
            className="flex-col items-start gap-0"
          >
            <span>Summary (CSV)</span>
            <span className="text-xs text-muted-foreground">The table as shown</span>
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => source && size && start(flowsExportURL(source), size)}
            className="flex-col items-start gap-0"
          >
            <span>Raw flows (CSV)</span>
            <span className="text-xs text-muted-foreground">
              {size?.capped
                ? `First ${formatCount(size.rows)} of ${formatRecords(size.matching)}`
                : size
                  ? formatRecords(size.rows)
                  : ""}
              {" · "}up to {formatRecords(rowCap)}
            </span>
          </DropdownMenuItem>
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** Describes a raw export that has started, from the report's counts. */
export function rawExportMessage(size: RawExportSize): string {
  if (size.capped) {
    return `Exporting the first ${formatCount(size.rows)} of the ${formatRecords(size.matching)} in this report, oldest first: the raw export row limit, which an admin can change in Settings. Narrow the time range or the filter to export the rest.`;
  }
  return `Exporting ${formatRecords(size.rows)}: every record in this report.`;
}
