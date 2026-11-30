import { useQuery } from "@tanstack/react-query";
import { ChevronDownIcon, DownloadIcon } from "lucide-react";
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
  download,
  type ExportSource,
  flowsExportURL,
  formatCount,
  formatRecords,
  type RawExportSize,
  rawExportSize,
  summaryExportURL,
} from "@/lib/export";
import { settingsQueryOptions } from "@/lib/settings";

/** The default raw export row cap, used until the settings load. */
const DEFAULT_ROW_CAP = 1_000_000;

interface ExportMenuProps {
  /** The report on screen; undefined while there is none to export. */
  source?: ExportSource;
  /** Called after a raw export starts, with its size. */
  onRawExport?: (size: RawExportSize) => void;
}

/** The Explore page's Export menu: the table as shown, or raw flow records. */
export function ExportMenu({ source, onRawExport }: ExportMenuProps) {
  const settings = useQuery(settingsQueryOptions);
  const rowCap = settings.data?.settings.export.raw_row_cap ?? DEFAULT_ROW_CAP;
  const size = source ? rawExportSize(source.result, rowCap) : undefined;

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
            onClick={() => source && download(summaryExportURL(source))}
            className="flex-col items-start gap-0"
          >
            <span>Summary (CSV)</span>
            <span className="text-xs text-muted-foreground">The table as shown</span>
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => {
              if (source && size) {
                download(flowsExportURL(source));
                onRawExport?.(size);
              }
            }}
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

/** Describes a raw export that has started. */
export function rawExportMessage(size: RawExportSize): string {
  if (size.capped) {
    return `The raw export has the first ${formatCount(size.rows)} of ${formatRecords(size.matching)} that match, oldest first: the row cap, which an admin can change in Settings. Narrow the time range or the filter to export the rest.`;
  }
  return `The raw export has ${formatRecords(size.rows)}: everything that matches.`;
}
