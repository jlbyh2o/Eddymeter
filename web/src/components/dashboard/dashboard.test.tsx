import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Device } from "@/lib/devices";
import type { ExploreRequest, ExploreResult, GroupValue, ResultRow } from "@/lib/explore";
import { device } from "@/test/devices";
import { Dashboard } from "./dashboard";

// ECharts needs a canvas, which jsdom lacks; the chart itself is tested in
// the Explore tests.
vi.mock("@/components/explore/traffic-chart", async (importOriginal) => {
  const mod = await importOriginal<typeof import("@/components/explore/traffic-chart")>();
  return {
    ...mod,
    TrafficChart: ({ result }: { result: ExploreResult }) => (
      <div data-testid="chart">{result.rows.map((r) => r.values[0]?.label).join(",")}</div>
    ),
  };
});

function gv(field: string, value: string, label = value): GroupValue {
  const quoted = /^[\w.:/-]+$/.test(value) ? value : `"${value}"`;
  return { value, label, filter: `${field} = ${quoted}` };
}

function row(values: GroupValue[], bytes: number, percent = 0): ResultRow {
  return { values, bytes, packets: 1, flows: 1, value: bytes * 8, percent, series: [1, 2] };
}

function result(rows: ResultRow[], flows = 10): ExploreResult {
  return {
    from: "2026-11-29T12:00:00Z",
    to: "2026-11-30T12:00:00Z",
    step: 300,
    metric: "bps",
    resolution: "raw",
    group_by: [],
    times: [0, 1],
    rows,
    total: { ...row([], 1000), flows },
    include_ignored: false,
    unknown_devices: [],
    notices: [],
  };
}

const reports: Record<string, ExploreResult> = {
  direction: result([
    row([gv("direction", "outbound")], 300),
    row([gv("direction", "internal")], 900),
    row([gv("direction", "inbound")], 700),
  ]),
  "internal.host": result([
    row([gv("internal.host", "10.0.20.15", "10.0.20.15 (Accounting)")], 600, 60),
    row([gv("internal.host", "10.0.20.16")], 400, 40),
  ]),
  service: result([row([gv("service", "443", "443 (HTTPS)")], 900, 90)]),
  "remote.as": result([row([gv("remote.as", "13335", "AS13335 Cloudflare")], 500, 50)]),
  "remote.country": result([row([gv("remote.country", "DE", "Germany")], 500, 50)]),
  "device,direction": result([
    row([gv("device", "Edge router"), gv("direction", "inbound")], 700),
    row([gv("device", "Edge router"), gv("direction", "outbound")], 300),
  ]),
};

interface Options {
  reports?: Record<string, ExploreResult>;
  failing?: string;
  devices?: Device[];
}

function stubFetch(opts: Options = {}) {
  const all = { ...reports, ...opts.reports };
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === "/api/explore/query") {
      const req = JSON.parse(String(init?.body)) as ExploreRequest;
      const key = req.group_by.join(",");
      if (key === opts.failing) {
        return Response.json({ error: "the report took too long" }, { status: 422 });
      }
      return Response.json(all[key]);
    }
    if (url === "/api/devices") {
      return Response.json({ devices: opts.devices ?? [] });
    }
    return Response.json({ datasets: [] });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function renderDashboard(view = { range: "24h", includeIgnored: false }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const rootRoute = createRootRoute({
    component: () => <Dashboard view={view} onViewChange={() => {}} />,
  });
  const router = createRouter({
    routeTree: rootRoute,
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

function hrefParams(el: HTMLElement): URLSearchParams {
  const href = el.getAttribute("href") ?? "";
  expect(href.startsWith("/explore?")).toBe(true);
  return new URL(href, "http://localhost").searchParams;
}

describe("Dashboard", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders every widget from the report API", async () => {
    const fetchMock = stubFetch();
    renderDashboard();
    expect(await screen.findByText("10.0.20.15 (Accounting)")).toBeInTheDocument();
    expect(await screen.findByText("443 (HTTPS)")).toBeInTheDocument();
    expect(await screen.findByText("AS13335 Cloudflare")).toBeInTheDocument();
    expect(await screen.findByText("Germany")).toBeInTheDocument();
    // The chart shows inbound and outbound only.
    expect(await screen.findByTestId("chart")).toHaveTextContent(/^inbound,outbound$/);
    const devices = screen.getByRole("region", { name: "Devices" });
    expect(within(devices).getByText("Edge router")).toBeInTheDocument();
    expect(within(devices).getByText("700 B")).toBeInTheDocument();
    expect(within(devices).getByText("300 B")).toBeInTheDocument();
    // Shares are shown next to the values.
    expect(screen.getByText("60.0%")).toBeInTheDocument();

    const bodies = fetchMock.mock.calls
      .filter(([url]) => url === "/api/explore/query")
      .map(([, init]) => JSON.parse(String(init?.body)) as ExploreRequest);
    expect(bodies).toHaveLength(6);
    for (const b of bodies) {
      expect(b).toMatchObject({ range: "24h", metric: "bps", include_ignored: false });
    }
  });

  it("links items and widgets to Explore with the same range and filter", async () => {
    stubFetch();
    renderDashboard({ range: "7d", includeIgnored: true });
    const host = await screen.findByRole("link", { name: "10.0.20.15 (Accounting)" });
    let p = hrefParams(host);
    expect(p.get("f")).toBe(
      "direction in (outbound, inbound, ignored) and internal.host = 10.0.20.15",
    );
    expect(p.get("r")).toBe("7d");
    expect(p.get("g")).toBe("service");
    expect(p.get("ig")).toBe("1");

    const hosts = screen.getByRole("region", { name: "Top internal hosts" });
    p = hrefParams(within(hosts).getByRole("link", { name: "Open in Explore" }));
    expect(p.get("f")).toBe("direction in (outbound, inbound, ignored)");
    expect(p.get("g")).toBe("internal.host");

    const inbound = await screen.findByRole("link", { name: "Inbound" });
    p = hrefParams(inbound);
    expect(p.get("f")).toBe("direction = inbound");
    expect(p.get("g")).toBe("internal.host");

    const devices = screen.getByRole("region", { name: "Devices" });
    p = hrefParams(within(devices).getByRole("link", { name: "Edge router" }));
    expect(p.get("f")).toBe('direction in (outbound, inbound, ignored) and device = "Edge router"');
    p = hrefParams(within(devices).getByRole("link", { name: /Outbound/ }));
    expect(p.get("f")).toBe('device = "Edge router" and direction = outbound');
  });

  it("counts ignored interfaces only when they are included", async () => {
    const ignored = {
      direction: result([
        row([gv("direction", "inbound")], 700),
        row([gv("direction", "ignored")], 50),
        row([gv("direction", "outbound")], 300),
      ]),
      "device,direction": result([
        row([gv("device", "Edge router"), gv("direction", "inbound")], 700),
        row([gv("device", "Edge router"), gv("direction", "ignored")], 50),
      ]),
    };
    const fetchMock = stubFetch({ reports: ignored });
    renderDashboard({ range: "24h", includeIgnored: true });
    expect(await screen.findByTestId("chart")).toHaveTextContent(/^inbound,outbound,ignored$/);
    expect(screen.getByRole("link", { name: "Ignored" })).toBeInTheDocument();
    const devices = screen.getByRole("region", { name: "Devices" });
    expect(await within(devices).findByText("50 B")).toBeInTheDocument();
    const hostsBody = fetchMock.mock.calls
      .map(([, init]) => JSON.parse(String(init?.body ?? "{}")) as ExploreRequest)
      .find((b) => b.group_by?.[0] === "internal.host");
    expect(hostsBody).toMatchObject({
      filter: "direction in (outbound, inbound, ignored)",
      include_ignored: true,
    });
  });

  it("leaves ignored interfaces out by default", async () => {
    stubFetch({
      reports: {
        direction: result([
          row([gv("direction", "inbound")], 700),
          row([gv("direction", "ignored")], 50),
        ]),
      },
    });
    renderDashboard();
    expect(await screen.findByTestId("chart")).toHaveTextContent(/^inbound$/);
    expect(screen.queryByRole("link", { name: "Ignored" })).not.toBeInTheDocument();
  });

  it("shows an error in the widget whose report failed", async () => {
    stubFetch({ failing: "service" });
    renderDashboard();
    const services = await screen.findByRole("region", { name: "Top services" });
    expect(await within(services).findByText("the report took too long")).toBeInTheDocument();
    expect(within(services).getByRole("button", { name: "Try again" })).toBeInTheDocument();
    // The other widgets still render.
    expect(await screen.findByText("AS13335 Cloudflare")).toBeInTheDocument();
  });

  it("shows loading placeholders until reports arrive", () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => new Promise(() => {})),
    );
    renderDashboard();
    return screen.findAllByRole("status", { name: "Loading" }).then((s) => {
      expect(s.length).toBe(5);
    });
  });

  it("points to Devices when no flows were recorded", async () => {
    stubFetch({ reports: { direction: result([], 0) } });
    renderDashboard();
    expect(await screen.findByText("No flows recorded yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to Devices" })).toHaveAttribute("href", "/devices");
    expect(screen.queryByRole("region", { name: "Top services" })).not.toBeInTheDocument();
  });

  it("says when approved devices sent nothing in the range", async () => {
    stubFetch({
      reports: { direction: result([], 0) },
      devices: [device({ status: "approved", name: "Edge router" })],
    });
    renderDashboard();
    expect(await screen.findByText("No flows in the last 24 hours")).toBeInTheDocument();
  });
});
