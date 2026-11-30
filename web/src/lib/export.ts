import { ApiError } from "./api";
import type { ExploreResult } from "./explore";

// ---------------------------------------------------------------------------
// CSV export (internal/api/export.go).
//
// Exports are plain GET downloads: the browser saves the file as it arrives,
// so a large raw export never has to fit in the page's memory. A HEAD
// request first checks the request (and the session) without running it, so
// an error is shown on the page instead of being saved as the file. The
// request uses the report's own time range (result.from and result.to), so
// the file matches the table on screen even for a relative range that has
// moved on since.

/** What the Explore page shows: the report and the request behind it. */
export interface ExportSource {
  result: ExploreResult;
  /** Canonical filter text ("" for none). */
  filter: string;
  /** The number of top groups. */
  limit: number;
}

/** Returns the query parameters shared by both exports. */
export function exportParams({ result, filter, limit }: ExportSource): URLSearchParams {
  const p = new URLSearchParams({ from: result.from, to: result.to });
  if (filter !== "") {
    p.set("filter", filter);
  }
  if (result.include_ignored) {
    p.set("include_ignored", "1");
  }
  p.set("group_by", result.group_by.map((d) => d.field).join(","));
  p.set("metric", result.metric);
  p.set("limit", String(limit));
  return p;
}

/** The URL of the summary CSV: the top-N table as shown. */
export function summaryExportURL(src: ExportSource): string {
  return `/api/export/summary?${exportParams(src)}`;
}

/** The URL of the raw flow records CSV. */
export function flowsExportURL(src: ExportSource): string {
  const p = exportParams(src);
  // Grouping doesn't apply to raw records.
  p.delete("group_by");
  p.delete("metric");
  p.delete("limit");
  return `/api/export/flows?${p}`;
}

/** What a raw export will contain. */
export interface RawExportSize {
  /** Records that match the filter and time range. */
  matching: number;
  /** Records in the file. */
  rows: number;
  /** True if the row cap leaves records out. */
  capped: boolean;
}

/**
 * Works out the size of a raw export from the report: its total flow count
 * is the number of records the export matches (same filter, time range, and
 * ignored-interface choice), so whether the cap applies is known before
 * downloading.
 */
export function rawExportSize(result: ExploreResult, rowCap: number): RawExportSize {
  const matching = result.total.flows;
  return { matching, rows: Math.min(matching, rowCap), capped: matching > rowCap };
}

const count = new Intl.NumberFormat("en-US");

/** Formats a count with digit grouping, such as "1,000,000". */
export function formatCount(n: number): string {
  return count.format(n);
}

/** Formats a record count, such as "1,000,000 records". */
export function formatRecords(n: number): string {
  return `${formatCount(n)} ${n === 1 ? "record" : "records"}`;
}

/** The message for an export the server rejected; HEAD responses have no body. */
export function exportErrorMessage(status: number): string {
  switch (status) {
    case 401:
      return "Your session has expired. Sign in again to export.";
    case 400:
      return "The server rejected the export. Check the filter and the time range.";
    case 409:
      return "The export needs interface roles or subnet labels, which aren't available yet. Try again in a minute.";
    default:
      return `The export couldn't start (HTTP ${status}).`;
  }
}

/**
 * Checks an export request, then starts the download. It throws an
 * ApiError if the server rejects the request.
 */
export async function startExport(url: string): Promise<void> {
  const response = await fetch(url, { method: "HEAD", credentials: "same-origin" });
  if (!response.ok) {
    throw new ApiError(response.status, exportErrorMessage(response.status));
  }
  download(url);
}

/** Starts a browser download of url. */
export function download(url: string): void {
  const a = document.createElement("a");
  a.href = url;
  a.download = "";
  a.rel = "noopener";
  document.body.append(a);
  a.click();
  a.remove();
}
