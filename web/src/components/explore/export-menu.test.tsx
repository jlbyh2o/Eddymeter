import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ExploreResult } from "@/lib/explore";
import type { RawExportSize } from "@/lib/export";
import { settingsQueryOptions } from "@/lib/settings";
import { ExportMenu, rawExportMessage } from "./export-menu";

function result(flows: number): ExploreResult {
  const row = { values: [], bytes: 1, packets: 1, flows, value: 1, percent: 100, series: [] };
  return {
    from: "2026-11-30T11:00:00Z",
    to: "2026-11-30T12:00:00Z",
    step: 60,
    resolution: "raw",
    metric: "bps",
    group_by: [{ field: "direction", label: "Direction" }],
    times: [],
    rows: [],
    total: row,
    include_ignored: false,
    unknown_devices: [],
    notices: [],
  };
}

function renderMenu(
  flows: number | undefined,
  rowCap: number,
  onExport = vi.fn(),
  onError = vi.fn(),
) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(settingsQueryOptions.queryKey, {
    settings: { export: { raw_row_cap: rowCap } },
  } as never);
  const source = flows === undefined ? undefined : { result: result(flows), filter: "", limit: 10 };
  render(
    <QueryClientProvider client={client}>
      <ExportMenu source={source} onExport={onExport} onError={onError} />
    </QueryClientProvider>,
  );
  return { onExport, onError };
}

/** Answers HEAD preflights with status, and records them. */
function mockPreflight(status: number): string[] {
  const checked: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init?: RequestInit) => {
      checked.push(`${init?.method} ${url}`);
      return Promise.resolve(new Response(null, { status }));
    }),
  );
  return checked;
}

/** Records the URLs of downloads started through anchor clicks. */
function captureDownloads(): string[] {
  const urls: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    urls.push(this.getAttribute("href") ?? "");
  });
  return urls;
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("ExportMenu", () => {
  it("is disabled without a report", () => {
    renderMenu(undefined, 10);
    expect(screen.getByRole("button", { name: "Export" })).toHaveProperty("disabled", true);
  });

  it("checks, then downloads the summary", async () => {
    const checked = mockPreflight(200);
    const urls = captureDownloads();
    const { onExport } = renderMenu(5, 10);
    fireEvent.click(screen.getByRole("button", { name: "Export" }));
    fireEvent.click(await screen.findByText("Summary (CSV)"));
    const url =
      "/api/export/summary?from=2026-11-30T11%3A00%3A00Z&to=2026-11-30T12%3A00%3A00Z&group_by=direction&metric=bps&limit=10";
    await waitFor(() => expect(urls).toEqual([url]));
    expect(checked.filter((c) => c.startsWith("HEAD"))).toEqual([`HEAD ${url}`]);
    expect(onExport).toHaveBeenCalledWith(undefined);
  });

  it("reports a rejected export instead of downloading it", async () => {
    mockPreflight(401);
    const urls = captureDownloads();
    const { onExport, onError } = renderMenu(5, 10);
    fireEvent.click(screen.getByRole("button", { name: "Export" }));
    fireEvent.click(await screen.findByText("Raw flows (CSV)"));
    await waitFor(() =>
      expect(onError).toHaveBeenCalledWith("Your session has expired. Sign in again to export."),
    );
    expect(urls).toEqual([]);
    expect(onExport).not.toHaveBeenCalled();
  });

  it("shows the row cap and reports a capped raw export", async () => {
    mockPreflight(200);
    const urls = captureDownloads();
    const { onExport } = renderMenu(2_500, 1_000);
    fireEvent.click(screen.getByRole("button", { name: "Export" }));
    expect(
      await screen.findByText("First 1,000 of 2,500 records · up to 1,000 records"),
    ).toBeTruthy();
    fireEvent.click(screen.getByText("Raw flows (CSV)"));
    await waitFor(() =>
      expect(urls).toEqual([
        "/api/export/flows?from=2026-11-30T11%3A00%3A00Z&to=2026-11-30T12%3A00%3A00Z",
      ]),
    );
    expect(onExport).toHaveBeenCalledWith({ matching: 2_500, rows: 1_000, capped: true });
  });

  it("shows the record count under the cap", async () => {
    renderMenu(42, 1_000);
    fireEvent.click(screen.getByRole("button", { name: "Export" }));
    expect(await screen.findByText("42 records · up to 1,000 records")).toBeTruthy();
  });
});

describe("rawExportMessage", () => {
  it("says when the cap left records out", () => {
    const capped: RawExportSize = { matching: 3_000_000, rows: 1_000_000, capped: true };
    expect(rawExportMessage(capped)).toContain(
      "Exporting the first 1,000,000 of the 3,000,000 records in this report, oldest first",
    );
    expect(rawExportMessage({ matching: 7, rows: 7, capped: false })).toBe(
      "Exporting 7 records: every record in this report.",
    );
  });
});
