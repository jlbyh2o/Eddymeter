import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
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

function renderMenu(flows: number | undefined, rowCap: number, onRawExport = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(settingsQueryOptions.queryKey, {
    settings: { export: { raw_row_cap: rowCap } },
  } as never);
  const source = flows === undefined ? undefined : { result: result(flows), filter: "", limit: 10 };
  render(
    <QueryClientProvider client={client}>
      <ExportMenu source={source} onRawExport={onRawExport} />
    </QueryClientProvider>,
  );
  return onRawExport;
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
});

describe("ExportMenu", () => {
  it("is disabled without a report", () => {
    renderMenu(undefined, 10);
    expect(screen.getByRole("button", { name: "Export" })).toHaveProperty("disabled", true);
  });

  it("downloads the summary", async () => {
    const urls = captureDownloads();
    renderMenu(5, 10);
    fireEvent.click(screen.getByRole("button", { name: "Export" }));
    fireEvent.click(await screen.findByText("Summary (CSV)"));
    expect(urls).toEqual([
      "/api/export/summary?from=2026-11-30T11%3A00%3A00Z&to=2026-11-30T12%3A00%3A00Z&group_by=direction&metric=bps&limit=10",
    ]);
  });

  it("shows the row cap and reports a capped raw export", async () => {
    const urls = captureDownloads();
    const onRawExport = renderMenu(2_500, 1_000);
    fireEvent.click(screen.getByRole("button", { name: "Export" }));
    expect(
      await screen.findByText("First 1,000 of 2,500 records · up to 1,000 records"),
    ).toBeTruthy();
    fireEvent.click(screen.getByText("Raw flows (CSV)"));
    expect(urls).toEqual([
      "/api/export/flows?from=2026-11-30T11%3A00%3A00Z&to=2026-11-30T12%3A00%3A00Z",
    ]);
    expect(onRawExport).toHaveBeenCalledWith({ matching: 2_500, rows: 1_000, capped: true });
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
      "first 1,000,000 of 3,000,000 records that match, oldest first",
    );
    expect(rawExportMessage({ matching: 7, rows: 7, capped: false })).toBe(
      "The raw export has 7 records: everything that matches.",
    );
  });
});
