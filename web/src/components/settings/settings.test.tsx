import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { SettingsResponse } from "@/lib/settings";
import type { StorageReport } from "@/lib/storage";
import { exporterSetupFetch } from "@/test/exporter-setup";
import { emptyStorageReport, storageReport } from "@/test/storage";
import { AuditSettings } from "./audit-settings";
import { CollectionSettings } from "./collection-settings";
import { OrganizationSettings } from "./organization-settings";
import { ReferenceDataSettings, ReferenceDataStatus } from "./reference-data-settings";
import { RetentionSettings } from "./retention-settings";
import { UpdateSettings } from "./update-settings";

afterEach(() => {
  vi.unstubAllGlobals();
});

function response(overrides: Partial<SettingsResponse["server"]> = {}): SettingsResponse {
  return {
    settings: {
      organization: { name: "", time_zone: "" },
      retention: { flow_days: 30, hourly_days: 365 },
      collection: { listen_addrs: [":2055", ":4739"], sflow_listen_addrs: [":6343"] },
      reference_data: {
        geo_source: "dbip-lite",
        maxmind_account_id: "",
        maxmind_license_key_set: false,
        ipinfo_token_set: false,
        ip2location_token_set: false,
      },
      export: { raw_row_cap: 1_000_000 },
      updates: { check: true },
      audit: { retention_days: 365 },
    },
    limits: {
      max_organization_name: 100,
      min_flow_retention_days: 1,
      max_flow_retention_days: 365,
      min_hourly_retention_days: 7,
      max_hourly_retention_days: 3650,
      max_listen_addrs: 16,
      max_raw_row_cap: 100_000_000,
      min_audit_retention_days: 1,
      max_audit_retention_days: 3650,
      geo_sources: [
        { id: "dbip-lite", name: "DB-IP Lite" },
        { id: "maxmind-geolite", name: "MaxMind GeoLite" },
        { id: "ipinfo-lite", name: "IPinfo Lite" },
        { id: "ip2location-lite", name: "IP2Location LITE" },
      ],
    },
    server: {
      https_addr: ":8443",
      http_addr: ":8080",
      flow_addrs_env: "EDDYMETER_FLOW_ADDRS",
      flow_addrs_override: null,
      flow_listening: ["[::]:2055", "[::]:4739", "[::]:6343"],
      flow_listen_problems: [],
      ...overrides,
    },
  };
}

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return { client, ...render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>) };
}

function requestOf(fetchMock: ReturnType<typeof vi.fn>, call = 0) {
  const [path, init] = fetchMock.mock.calls[call] as unknown as [string, RequestInit];
  return { path, method: init?.method, body: init?.body ? JSON.parse(init.body as string) : null };
}

describe("OrganizationSettings", () => {
  it("suggests the browser's time zone and saves the section", async () => {
    const saved = response();
    saved.settings.organization = { name: "Example", time_zone: "Asia/Tokyo" };
    const fetchMock = vi.fn(async () => Response.json(saved));
    vi.stubGlobal("fetch", fetchMock);
    const onSaved = vi.fn();
    renderWithQuery(<OrganizationSettings data={response()} canEdit onSaved={onSaved} />);

    const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    expect(screen.getByLabelText("Time zone")).toHaveValue(browserZone);
    fireEvent.change(screen.getByLabelText("Organization name"), {
      target: { value: " Example " },
    });
    fireEvent.change(screen.getByLabelText("Time zone"), { target: { value: "Asia/Tokyo" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(saved));
    expect(requestOf(fetchMock)).toEqual({
      path: "/api/settings/organization",
      method: "PUT",
      body: { name: "Example", time_zone: "Asia/Tokyo" },
    });
  });

  it("shows the server's message next to the field", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json(
          {
            error: '"Mars/Base" is not a known time zone.',
            fields: { time_zone: '"Mars/Base" is not a known time zone.' },
          },
          { status: 400 },
        ),
      ),
    );
    renderWithQuery(<OrganizationSettings data={response()} canEdit />);
    fireEvent.change(screen.getByLabelText("Time zone"), { target: { value: "Mars/Base" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText('"Mars/Base" is not a known time zone.')).toBeInTheDocument();
    expect(screen.getByLabelText("Time zone")).toHaveAttribute("aria-invalid", "true");
    // The message is shown once, by the field, not again above the form.
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("is read-only for viewers", () => {
    renderWithQuery(<OrganizationSettings data={response()} canEdit={false} />);
    expect(screen.getByLabelText("Organization name")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
  });
});

describe("RetentionSettings", () => {
  it("checks the range before saving", () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<RetentionSettings data={response()} canEdit />);
    const input = screen.getByLabelText("Keep flow records for (days)");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

    fireEvent.change(input, { target: { value: "400" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("Enter a whole number from 1 to 365.")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("keeps hourly totals at least as long as flow records", () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<RetentionSettings data={response()} canEdit />);
    fireEvent.change(screen.getByLabelText("Keep flow records for (days)"), {
      target: { value: "90" },
    });
    fireEvent.change(screen.getByLabelText("Keep hourly totals for (days)"), {
      target: { value: "60" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(
      screen.getByText("Keep hourly totals at least as long as flow records."),
    ).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("saves both retentions", async () => {
    const saved = response();
    saved.settings.retention = { flow_days: 14, hourly_days: 730 };
    const fetchMock = vi.fn(async () => Response.json(saved));
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<RetentionSettings data={response()} canEdit />);
    fireEvent.change(screen.getByLabelText("Keep flow records for (days)"), {
      target: { value: "14" },
    });
    fireEvent.change(screen.getByLabelText("Keep hourly totals for (days)"), {
      target: { value: "730" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(requestOf(fetchMock)).toEqual({
      path: "/api/settings/retention",
      method: "PUT",
      body: { flow_days: 14, hourly_days: 730 },
    });
  });
});

/** Renders ui inside a router, for components with links. */
function renderInRouter(ui: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const rootRoute = createRootRoute({ component: () => ui });
  const router = createRouter({
    routeTree: rootRoute,
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("CollectionSettings", () => {
  it("shows the ports and where exporters should send flows", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderInRouter(<CollectionSettings data={response()} canEdit />);
    expect(await screen.findByLabelText("NetFlow and IPFIX ports")).toHaveValue("2055\n4739");
    expect(screen.getByLabelText("sFlow ports")).toHaveValue("6343");
    expect(screen.getByText("UDP [::]:2055")).toBeInTheDocument();
    expect(await screen.findByText("192.0.2.10")).toBeInTheDocument();
    // The guidance names the sFlow port apart from the others.
    expect(screen.getByText("2055 or 4739")).toBeInTheDocument();
    expect(screen.getByText("sFlow port").nextElementSibling).toHaveTextContent("6343");
    expect(screen.getByRole("link", { name: "Devices" })).toHaveAttribute("href", "/devices");
  });

  it("keeps the typed ports and shows why the server rejected them", async () => {
    const reason = "UDP port 9995 is already in use by another program.";
    const fetchMock = exporterSetupFetch(async () =>
      Response.json({ error: reason, fields: { listen_addrs: reason } }, { status: 400 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderInRouter(<CollectionSettings data={response()} canEdit />);

    fireEvent.change(await screen.findByLabelText("NetFlow and IPFIX ports"), {
      target: { value: "9995\n4739" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText(reason)).toBeInTheDocument();
    const put = fetchMock.mock.calls.findIndex(([, init]) => init?.method === "PUT");
    expect(requestOf(fetchMock, put)).toEqual({
      path: "/api/settings/collection",
      method: "PUT",
      body: { listen_addrs: ["9995", "4739"], sflow_listen_addrs: ["6343"] },
    });
    expect(screen.getByLabelText("NetFlow and IPFIX ports")).toHaveValue("9995\n4739");
  });

  it("saves the sFlow ports and shows errors on them", async () => {
    const reason = "Port 2055 is already a NetFlow and IPFIX port.";
    const fetchMock = exporterSetupFetch(async () =>
      Response.json({ error: reason, fields: { sflow_listen_addrs: reason } }, { status: 400 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderInRouter(<CollectionSettings data={response()} canEdit />);

    fireEvent.change(await screen.findByLabelText("sFlow ports"), {
      target: { value: "2055" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText(reason)).toBeInTheDocument();
    expect(screen.getByLabelText("sFlow ports")).toHaveAttribute("aria-invalid", "true");
    const put = fetchMock.mock.calls.findIndex(([, init]) => init?.method === "PUT");
    expect(requestOf(fetchMock, put).body).toEqual({
      listen_addrs: ["2055", "4739"],
      sflow_listen_addrs: ["2055"],
    });
  });

  it("warns about ports that could not be opened", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderInRouter(
      <CollectionSettings
        data={response({
          flow_listen_problems: ["UDP port 6343 is already in use by another program."],
        })}
        canEdit
      />,
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "UDP port 6343 is already in use by another program.",
    );
  });

  it("tries ports that could not be opened again", async () => {
    const problem = "UDP port 6343 is already in use by another program.";
    const fetchMock = exporterSetupFetch(async () => Response.json(response()));
    vi.stubGlobal("fetch", fetchMock);
    const onSaved = vi.fn();
    renderInRouter(
      <CollectionSettings
        data={response({ flow_listen_problems: [problem] })}
        canEdit
        onSaved={onSaved}
      />,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(true),
    );
    const put = fetchMock.mock.calls.findIndex(([, init]) => init?.method === "PUT");
    expect(requestOf(fetchMock, put)).toMatchObject({
      path: "/api/settings/collection",
      body: { listen_addrs: [":2055", ":4739"], sflow_listen_addrs: [":6343"] },
    });
    expect(onSaved).not.toHaveBeenCalled();
  });

  it("says when trying again fails", async () => {
    vi.stubGlobal(
      "fetch",
      exporterSetupFetch(async () =>
        Response.json({ error: "could not apply the change: boom" }, { status: 500 }),
      ),
    );
    renderInRouter(
      <CollectionSettings
        data={response({
          flow_listen_problems: ["UDP port 6343 is already in use by another program."],
        })}
        canEdit
      />,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
    expect(await screen.findByText(/boom/)).toBeInTheDocument();
  });

  it("says when an environment variable overrides the ports", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderInRouter(
      <CollectionSettings
        data={response({
          flow_addrs_override: ["127.0.0.1:9995"],
          flow_listening: ["127.0.0.1:9995"],
        })}
        canEdit
      />,
    );
    expect(await screen.findByText("EDDYMETER_FLOW_ADDRS")).toBeInTheDocument();
    expect(screen.getAllByText(/127\.0\.0\.1:9995/).length).toBeGreaterThan(0);
  });
});

describe("UpdateSettings", () => {
  it("turns the update check off and shows the version", async () => {
    const off = response();
    off.settings.updates = { check: false };
    const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
      if (init?.method === "PUT") {
        return Response.json(off);
      }
      if (path === "/api/updates") {
        return Response.json({
          enabled: true,
          current_version: "1.2.3",
          development_build: false,
          update_available: false,
          latest_release: null,
          checked_at: "2026-11-30T12:00:00Z",
        });
      }
      return Response.json({ error: "not found" }, { status: 404 });
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<UpdateSettings data={response()} canEdit />);

    expect(await screen.findByText(/It is up to date/)).toHaveTextContent(
      "This server runs version 1.2.3.",
    );
    const box = screen.getByRole("checkbox", { name: "Check for updates" });
    expect(box).toBeChecked();
    fireEvent.click(box);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(true),
    );
    const put = fetchMock.mock.calls.findIndex(([, init]) => init?.method === "PUT");
    expect(requestOf(fetchMock, put)).toMatchObject({
      path: "/api/settings/updates",
      body: { check: false },
    });
  });
});

describe("AuditSettings", () => {
  it("checks and saves the audit log retention", async () => {
    const saved = response();
    saved.settings.audit = { retention_days: 90 };
    const fetchMock = vi.fn(async (..._args: unknown[]) => Response.json(saved));
    vi.stubGlobal("fetch", fetchMock);
    renderInRouter(<AuditSettings data={response()} canEdit />);

    const field = await screen.findByLabelText("Keep audit log entries for (days)");
    expect(field).toHaveValue(365);
    expect(screen.getByRole("link", { name: "audit log" })).toHaveAttribute("href", "/audit-log");
    fireEvent.change(field, { target: { value: "0" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Enter a whole number from 1 to 3,650.")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();

    fireEvent.change(field, { target: { value: "90" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(requestOf(fetchMock)).toMatchObject({
      path: "/api/settings/audit",
      method: "PUT",
      body: { retention_days: 90 },
    });
  });
});

describe("ReferenceDataStatus", () => {
  const dataset = {
    name: "asn",
    description: "AS numbers and names",
    source: "DB-IP Lite",
    sourceId: "dbip-lite",
    version: "2026-11",
    loaded: true,
    state: "ok",
    updatedAt: "2026-11-15T12:00:00Z",
    checkedAt: "2026-11-15T12:00:00Z",
  };

  it("checks for updates on request and polls until the check is done", async () => {
    let checking = false;
    const fetchMock = vi.fn(async (_path: string, init?: RequestInit) => {
      if (init?.method === "POST") {
        checking = true;
        return Response.json({ datasets: [dataset], checking }, { status: 202 });
      }
      const body = { datasets: [dataset], checking };
      checking = false;
      return Response.json(body);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<ReferenceDataStatus canCheck />);

    expect(await screen.findByText("AS numbers and names")).toBeInTheDocument();
    expect(screen.getByText("Up to date")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Check for updates now" }));
    expect(await screen.findByRole("button", { name: "Checking…" })).toBeDisabled();
    expect(fetchMock.mock.calls.some(([p]) => p === "/api/reference-data/check")).toBe(true);
    await waitFor(
      () =>
        expect(screen.getByRole("button", { name: "Check for updates now" })).not.toBeDisabled(),
      { timeout: 5000 },
    );
  });

  it("shows times in the organization's time zone", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ datasets: [dataset], checking: false })),
    );
    const settings = response();
    settings.settings.organization.time_zone = "Asia/Tokyo";
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(["settings"], settings);
    render(
      <QueryClientProvider client={client}>
        <ReferenceDataStatus canCheck={false} />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("Times are in Asia/Tokyo.")).toBeInTheDocument();
    // 12:00 UTC is 21:00 in Tokyo.
    expect(await screen.findAllByText(/9:00/)).toHaveLength(2);
  });

  it("hides the check button from viewers", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ datasets: [dataset], checking: false })),
    );
    renderWithQuery(<ReferenceDataStatus canCheck={false} />);
    expect(await screen.findByText("AS numbers and names")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Check for updates now" })).toBeNull();
  });
});

describe("RetentionSettings with storage", () => {
  function storageFetch(report: StorageReport) {
    return vi.fn(async (path: string) =>
      path === "/api/storage"
        ? Response.json(report)
        : Response.json({ error: "not found" }, { status: 404 }),
    );
  }

  it("shows the disk use and updates the estimate as the retention changes", async () => {
    vi.stubGlobal("fetch", storageFetch(storageReport()));
    renderWithQuery(<RetentionSettings data={response()} canEdit showStorage />);
    const card = await screen.findByRole("region", { name: "Storage" });
    expect(await within(card).findByText("7.00 GB (70,000,000 records)")).toBeInTheDocument();
    expect(within(card).getByText("1.00 GB (1,000,000 rows)")).toBeInTheDocument();
    expect(within(card).getByText("12.0 MB")).toBeInTheDocument();
    expect(within(card).getByText("200 GB of 500 GB (40%)")).toBeInTheDocument();
    expect(card).toHaveTextContent("grows by about 1.10 GB a day");
    expect(card).toHaveTextContent("Confidence: high");
    // 31 days of flow records and 396 of hourly totals.
    expect(within(card).getByText("70.6 GB")).toBeInTheDocument();
    expect(card).toHaveTextContent("That is 62.6 GB more than now, and 200 GB is free.");

    fireEvent.change(screen.getByLabelText("Keep flow records for (days)"), {
      target: { value: "7" },
    });
    expect(within(card).getByText("47.6 GB")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Keep flow records for (days)"), {
      target: { value: "" },
    });
    expect(card).toHaveTextContent("Enter the retention to see an estimate.");
  });

  it("warns when the estimate doesn't fit in the free space", async () => {
    vi.stubGlobal(
      "fetch",
      storageFetch(storageReport({ disk: { path: "/", free_bytes: 100e9, total_bytes: 400e9 } })),
    );
    renderWithQuery(<RetentionSettings data={response()} canEdit showStorage />);
    const card = await screen.findByRole("region", { name: "Storage" });
    expect(await within(card).findByRole("alert")).toHaveTextContent(
      "That is 62.6 GB more than now, but 100 GB is free and 40.0 GB of it should stay free. Shorten the retention or add disk space.",
    );

    fireEvent.change(screen.getByLabelText("Keep flow records for (days)"), {
      target: { value: "7" },
    });
    expect(within(card).queryByRole("alert")).toBeNull();
    expect(card).toHaveTextContent("That is 39.6 GB more than now, and 100 GB is free.");
  });

  it("explains that the estimate needs flows", async () => {
    vi.stubGlobal(
      "fetch",
      storageFetch({
        ...emptyStorageReport(),
        disk: { path: "/", free_bytes: 3e9, total_bytes: 20e9 },
      }),
    );
    renderWithQuery(<RetentionSettings data={response()} canEdit showStorage />);
    expect(
      await screen.findByText(
        /An estimate of the disk space the retention needs appears here once flows arrive/,
      ),
    ).toBeInTheDocument();
    // A disk that is almost full is reported even without an estimate.
    expect(screen.getByRole("alert")).toHaveTextContent("The ClickHouse disk is almost full");
  });
});

describe("ReferenceDataSettings", () => {
  const status = { checking: false, geoSource: "maxmind-geolite", datasets: [] };

  function withSource(
    reference_data: Partial<SettingsResponse["settings"]["reference_data"]>,
  ): SettingsResponse {
    const data = response();
    data.settings.reference_data = { ...data.settings.reference_data, ...reference_data };
    return data;
  }

  /** A fetch mock that answers each API path with the given body. */
  function routes(bodies: Record<string, () => Response>) {
    return vi.fn(async (path: string, _init?: RequestInit) => {
      const body = bodies[path];
      if (!body) {
        throw new Error(`unexpected request to ${path}`);
      }
      return body();
    });
  }

  it("tests the credentials without saving them, then saves them", async () => {
    const saved = withSource({
      geo_source: "maxmind-geolite",
      maxmind_account_id: "123456",
      maxmind_license_key_set: true,
    });
    const fetchMock = routes({
      "/api/reference-data": () => Response.json(status),
      "/api/settings/reference-data/test": () => Response.json({ ok: true }),
      "/api/settings/reference-data": () => Response.json(saved),
    });
    vi.stubGlobal("fetch", fetchMock);
    const onSaved = vi.fn();
    renderWithQuery(
      <ReferenceDataSettings
        data={withSource({ geo_source: "maxmind-geolite" })}
        canEdit
        onSaved={onSaved}
      />,
    );

    expect(screen.getByText(/MaxMind GeoLite is free/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("MaxMind account ID"), {
      target: { value: "123456" },
    });
    fireEvent.change(screen.getByLabelText("License key"), { target: { value: "key_123" } });
    fireEvent.click(screen.getByRole("button", { name: "Test credentials" }));
    expect(await screen.findByText(/The credentials work/)).toBeInTheDocument();
    const testCall = fetchMock.mock.calls.findIndex(
      ([path]) => path === "/api/settings/reference-data/test",
    );
    expect(requestOf(fetchMock, testCall)).toEqual({
      path: "/api/settings/reference-data/test",
      method: "POST",
      body: {
        geo_source: "maxmind-geolite",
        maxmind_account_id: "123456",
        maxmind_license_key: "key_123",
        ipinfo_token: "",
        ip2location_token: "",
      },
    });

    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(saved));
    const put = fetchMock.mock.calls.findIndex(([, init]) => init?.method === "PUT");
    expect(requestOf(fetchMock, put).body).toEqual({
      geo_source: "maxmind-geolite",
      maxmind_account_id: "123456",
      maxmind_license_key: "key_123",
      ipinfo_token: "",
      ip2location_token: "",
    });
  });

  it("shows why the credentials were rejected", async () => {
    vi.stubGlobal(
      "fetch",
      routes({
        "/api/reference-data": () => Response.json(status),
        "/api/settings/reference-data/test": () =>
          Response.json({
            ok: false,
            rejected: true,
            message: "IPinfo did not accept the access token (HTTP 403)",
          }),
      }),
    );
    renderWithQuery(
      <ReferenceDataSettings
        data={withSource({ geo_source: "ipinfo-lite", ipinfo_token_set: true })}
        canEdit
      />,
    );

    // A saved token is never shown; leaving the field blank keeps it.
    const tokenInput = screen.getByLabelText("Access token");
    expect(tokenInput).toHaveValue("");
    expect(tokenInput).toHaveAttribute("type", "password");
    expect(screen.getByText("Leave blank to keep the saved token.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Test credentials" }));
    expect(await screen.findByText("The credentials were rejected")).toBeInTheDocument();
    expect(
      screen.getByText("IPinfo did not accept the access token (HTTP 403)"),
    ).toBeInTheDocument();
  });

  it("saves an IP2Location token without testing it", async () => {
    const saved = withSource({ geo_source: "ip2location-lite", ip2location_token_set: true });
    const fetchMock = routes({
      "/api/reference-data": () => Response.json(status),
      "/api/settings/reference-data": () => Response.json(saved),
    });
    vi.stubGlobal("fetch", fetchMock);
    const onSaved = vi.fn();
    renderWithQuery(
      <ReferenceDataSettings
        data={withSource({ geo_source: "ip2location-lite" })}
        canEdit
        onSaved={onSaved}
      />,
    );

    expect(screen.getByText(/IP2Location LITE is free/)).toBeInTheDocument();
    // Testing would count as a download.
    expect(screen.queryByRole("button", { name: "Test credentials" })).not.toBeInTheDocument();
    expect(screen.getByText(/the token can't be tested here/)).toBeInTheDocument();
    const tokenInput = screen.getByLabelText("Download token");
    expect(tokenInput).toHaveAttribute("type", "password");
    fireEvent.change(tokenInput, { target: { value: "Ab12cD34" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(saved));
    const put = fetchMock.mock.calls.findIndex(([, init]) => init?.method === "PUT");
    expect(requestOf(fetchMock, put).body).toEqual({
      geo_source: "ip2location-lite",
      maxmind_account_id: "",
      maxmind_license_key: "",
      ipinfo_token: "",
      ip2location_token: "Ab12cD34",
    });
  });

  it("shows missing credentials by their fields", async () => {
    vi.stubGlobal(
      "fetch",
      routes({
        "/api/reference-data": () => Response.json(status),
        "/api/settings/reference-data/test": () =>
          Response.json(
            {
              error: "Enter your IPinfo access token.",
              fields: { ipinfo_token: "Enter your IPinfo access token." },
            },
            { status: 400 },
          ),
      }),
    );
    renderWithQuery(
      <ReferenceDataSettings data={withSource({ geo_source: "ipinfo-lite" })} canEdit />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Test credentials" }));
    expect(await screen.findByText("Enter your IPinfo access token.")).toBeInTheDocument();
    expect(screen.getByLabelText("Access token")).toHaveAttribute("aria-invalid", "true");
  });

  it("needs no credentials for DB-IP Lite and credits the source in use", async () => {
    vi.stubGlobal(
      "fetch",
      routes({
        "/api/reference-data": () =>
          Response.json({
            checking: false,
            geoSource: "dbip-lite",
            datasets: [
              {
                name: "asn",
                description: "AS numbers and names",
                source: "DB-IP Lite",
                sourceId: "dbip-lite",
                version: "2026-11",
                loaded: true,
                state: "ok",
              },
            ],
          }),
      }),
    );
    renderWithQuery(<ReferenceDataSettings data={response()} canEdit />);
    expect(screen.queryByRole("button", { name: "Test credentials" })).toBeNull();
    expect(screen.queryByLabelText("License key")).toBeNull();
    expect(
      await screen.findByRole("link", { name: "IP Geolocation by DB-IP" }),
    ).toBeInTheDocument();
  });

  it("shows a rejected key in the status", async () => {
    vi.stubGlobal(
      "fetch",
      routes({
        "/api/reference-data": () =>
          Response.json({
            checking: false,
            geoSource: "maxmind-geolite",
            datasets: [
              {
                name: "asn",
                description: "AS numbers and names",
                source: "DB-IP Lite",
                sourceId: "dbip-lite",
                version: "2026-11",
                loaded: true,
                state: "rejected",
                message: "MaxMind did not accept the account ID and license key (HTTP 401).",
              },
            ],
          }),
      }),
    );
    renderWithQuery(<ReferenceDataStatus canCheck />);
    expect(await screen.findByText("Key rejected")).toBeInTheDocument();
  });
});
