import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { User } from "@/lib/auth";
import type { BackupSummary } from "@/lib/backup";
import type { Device } from "@/lib/devices";
import type { DeviceInterface } from "@/lib/interfaces";
import type { SettingsResponse } from "@/lib/settings";
import type { SetupProgress, StepId, SystemCheck } from "@/lib/setup-wizard";
import type { StorageReport } from "@/lib/storage";
import { device } from "@/test/devices";
import { exporterSetupFetch } from "@/test/exporter-setup";
import { deviceInterface, suggestedWAN } from "@/test/interfaces";
import { pickOption } from "@/test/select";
import { emptyStorageReport, storageReport } from "@/test/storage";
import { SetupWizard } from "./setup-wizard";

afterEach(() => {
  vi.unstubAllGlobals();
});

const admin: User = {
  id: 1,
  username: "admin",
  display_name: "Admin",
  role: "admin",
  created_at: "2026-06-01T12:00:00Z",
  last_login_at: null,
  two_factor_enabled: false,
};

const gib = 1024 ** 3;

function systemCheck(overrides: Partial<SystemCheck> = {}): SystemCheck {
  return {
    status: "ok",
    databases: [
      { name: "PostgreSQL", status: "ok", version: "18.1" },
      { name: "ClickHouse", status: "ok", version: "25.12.1.1" },
    ],
    memory: {
      status: "ok",
      total_bytes: 16 * gib,
      available_bytes: 9 * gib,
      min_bytes: 4 * gib,
      recommended_bytes: 8 * gib,
    },
    disk: {
      status: "ok",
      path: "/var/lib/eddymeter",
      total_bytes: 500 * gib,
      free_bytes: 200 * gib,
      min_free_bytes: gib,
      recommended_free_bytes: 10 * gib,
    },
    ...overrides,
  };
}

const settings: SettingsResponse = {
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
    geo_sources: [{ id: "dbip-lite", name: "DB-IP Lite" }],
  },
  server: {
    https_addr: ":8443",
    http_addr: ":8080",
    flow_addrs_env: "EDDYMETER_FLOW_ADDRS",
    flow_addrs_override: null,
    flow_listening: ["[::]:2055", "[::]:4739"],
    flow_listen_problems: [],
  },
};

function progress(overrides: Partial<SetupProgress> = {}): SetupProgress {
  return { step: "", skipped: [], completed: false, completed_at: null, ...overrides };
}

const backupSummary: BackupSummary = {
  version: 1,
  eddymeter_version: "1.2.3",
  created_at: "2026-06-01T12:00:00Z",
  users: 3,
  admins: 1,
  devices: 2,
  interfaces: 12,
  snmp_devices: 1,
  subnet_labels: 4,
  saved_views: 1,
  tls_certificate: true,
  organization_name: "Example Co",
};

interface FakeServer {
  check?: SystemCheck;
  storage?: StorageReport;
  devices?: Device[];
  interfaces?: DeviceInterface[];
}

/** A fetch mock that answers the APIs the wizard uses like the server. */
function fakeServer({
  check = systemCheck(),
  storage = emptyStorageReport(),
  devices = [],
  interfaces = [],
}: FakeServer = {}) {
  return exporterSetupFetch(async (path, init) => {
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(init.body as string) : null;
    switch (`${method} ${path}`) {
      case "GET /api/setup/system-check":
        return Response.json(check);
      case "POST /api/setup/admin":
        return Response.json(admin, { status: 201 });
      case "PUT /api/setup/progress":
        return Response.json(progress({ step: body.step, skipped: body.skipped }));
      case "POST /api/setup/restore/check":
      case "POST /api/setup/restore":
        if (body.passphrase !== "the right passphrase") {
          return Response.json({ error: "The passphrase is wrong." }, { status: 400 });
        }
        return Response.json({ summary: backupSummary });
      case "POST /api/setup/complete":
        return Response.json(progress({ step: "done", completed: true }));
      case "GET /api/settings":
        return Response.json(settings);
      case "GET /api/devices":
        return Response.json({ devices });
      case "GET /api/interfaces":
        return Response.json({ interfaces });
      case "GET /api/devices/1/interfaces":
        return Response.json({ interfaces: interfaces.filter((i) => i.device_id === 1) });
      case "GET /api/reference-data":
        return Response.json({ datasets: [], checking: false });
      case "GET /api/storage":
        return Response.json(storage);
    }
    return Response.json({ error: "not found" }, { status: 404 });
  });
}

function renderWizard(
  step: StepId,
  { user = admin, saved = progress() }: { user?: User | null; saved?: SetupProgress | null } = {},
) {
  const onStepChange = vi.fn();
  const onFinished = vi.fn();
  const onRestored = vi.fn();
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const rootRoute = createRootRoute({
    component: () => (
      <SetupWizard
        step={step}
        user={user}
        progress={user ? saved : null}
        onStepChange={onStepChange}
        onFinished={onFinished}
        onRestored={onRestored}
      />
    ),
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
  return { onStepChange, onFinished, onRestored, client };
}

function requests(fetchMock: ReturnType<typeof vi.fn>, method: string, path: string) {
  return fetchMock.mock.calls
    .map(([p, init]) => ({ path: p as string, init: init as RequestInit | undefined }))
    .filter((c) => c.path === path && (c.init?.method ?? "GET") === method)
    .map((c) => (c.init?.body ? JSON.parse(c.init.body as string) : null));
}

describe("SetupWizard", () => {
  it("shows the system check on the welcome step", async () => {
    vi.stubGlobal(
      "fetch",
      fakeServer({
        check: systemCheck({
          status: "warning",
          memory: {
            ...systemCheck().memory,
            status: "warning",
            total_bytes: 6 * gib,
            message: "This server has 6 GiB of memory.",
          },
        }),
      }),
    );
    const { onStepChange } = renderWizard("welcome", { user: null });

    expect(await screen.findByText("Reachable, version 18.1")).toBeInTheDocument();
    expect(screen.getByText("This server has 6 GiB of memory.")).toBeInTheDocument();
    expect(screen.getByText(/200 GiB free of 500 GiB/)).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Setup progress" })).toBeInTheDocument();
    expect(screen.getByRole("listitem", { current: "step" })).toHaveTextContent("Welcome");

    // Warnings don't stop the admin.
    fireEvent.click(screen.getByRole("button", { name: "Get started" }));
    expect(onStepChange).toHaveBeenCalledWith("admin");
  });

  it("restores a backup on a fresh install", async () => {
    const fetchMock = fakeServer();
    vi.stubGlobal("fetch", fetchMock);
    const { onRestored, onStepChange, client } = renderWizard("welcome", { user: null });

    fireEvent.click(await screen.findByRole("button", { name: "Restore a backup" }));
    const form = screen.getByRole("form", { name: "Restore a backup" });
    // Nothing is sent without a file.
    fireEvent.click(within(form).getByRole("button", { name: "Check backup" }));
    expect(await within(form).findByText("Choose the backup file.")).toBeInTheDocument();

    const text = '{\n  "format": "eddymeter-config-backup"\n}\n';
    fireEvent.change(within(form).getByLabelText("Backup file"), {
      target: { files: [new File([text], "eddymeter-backup.json", { type: "application/json" })] },
    });
    fireEvent.change(within(form).getByLabelText("Passphrase"), {
      target: { value: "wrong passphrase" },
    });
    await waitFor(() =>
      expect(within(form).getByRole("button", { name: "Check backup" })).toBeEnabled(),
    );
    fireEvent.click(within(form).getByRole("button", { name: "Check backup" }));
    expect(await within(form).findByText("The passphrase is wrong.")).toBeInTheDocument();

    fireEvent.change(within(form).getByLabelText("Passphrase"), {
      target: { value: "the right passphrase" },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Check backup" }));
    const contents = await within(form).findByRole("region", { name: "Backup contents" });
    expect(contents).toHaveTextContent("by Eddymeter 1.2.3 for Example Co");
    expect(contents).toHaveTextContent("3 users (1 admin)");
    expect(contents).toHaveTextContent("2 devices with 12 interfaces, 1 polled with SNMP");
    expect(contents).toHaveTextContent("An uploaded TLS certificate");
    expect(requests(fetchMock, "POST", "/api/setup/restore")).toHaveLength(0);

    fireEvent.click(within(form).getByRole("button", { name: "Restore" }));
    await waitFor(() => expect(onRestored).toHaveBeenCalled());
    // The file is sent as it was read, so its contents arrive unchanged.
    expect(requests(fetchMock, "POST", "/api/setup/restore")).toEqual([
      { backup: text, passphrase: "the right passphrase" },
    ]);
    expect(client.getQueryData(["setup", "status"])).toEqual({ needs_setup: false });
    expect(onStepChange).not.toHaveBeenCalled();
  });

  it("shows what a restore couldn't apply before signing in", async () => {
    vi.stubGlobal(
      "fetch",
      exporterSetupFetch(async (path) => {
        if (path === "/api/setup/system-check") {
          return Response.json(systemCheck());
        }
        const warnings =
          path === "/api/setup/restore" ? ["The backup's flow ports couldn't be opened."] : [];
        return Response.json({ summary: { ...backupSummary, warnings } });
      }),
    );
    const { onRestored } = renderWizard("welcome", { user: null });
    fireEvent.click(await screen.findByRole("button", { name: "Restore a backup" }));
    const form = screen.getByRole("form", { name: "Restore a backup" });
    fireEvent.change(within(form).getByLabelText("Backup file"), {
      target: { files: [new File(["{}"], "backup.json")] },
    });
    fireEvent.change(within(form).getByLabelText("Passphrase"), { target: { value: "x" } });
    fireEvent.click(within(form).getByRole("button", { name: "Check backup" }));
    fireEvent.click(await within(form).findByRole("button", { name: "Restore" }));

    expect(
      await screen.findByText("The backup's flow ports couldn't be opened."),
    ).toBeInTheDocument();
    expect(onRestored).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(onRestored).toHaveBeenCalled();
  });

  it("offers a restore only before the first admin exists", async () => {
    vi.stubGlobal("fetch", fakeServer());
    renderWizard("welcome");
    expect(await screen.findByText("Reachable, version 18.1")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Restore a backup" })).not.toBeInTheDocument();
  });

  it("can't go on while a database is down", async () => {
    const check = systemCheck({ status: "failed" });
    check.databases[1] = { name: "ClickHouse", status: "failed", message: "ClickHouse is down." };
    vi.stubGlobal("fetch", fakeServer({ check }));
    renderWizard("welcome", { user: null });

    expect(await screen.findByText("ClickHouse is down.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Get started" })).toBeDisabled();
  });

  it("lets the admin go on when the check itself fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: "internal error" }, { status: 500 })),
    );
    renderWizard("welcome", { user: null });
    expect(await screen.findByText("internal error")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Get started" })).toBeEnabled();
  });

  it("creates the admin account and moves on signed in", async () => {
    const fetchMock = fakeServer();
    vi.stubGlobal("fetch", fetchMock);
    const { onStepChange, client } = renderWizard("admin", { user: null });

    fireEvent.change(await screen.findByLabelText("Username"), { target: { value: "admin" } });
    fireEvent.change(screen.getByLabelText("Password"), {
      target: { value: "a long password" },
    });
    fireEvent.change(screen.getByLabelText("Confirm password"), {
      target: { value: "a long password" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create admin account" }));

    await waitFor(() => expect(onStepChange).toHaveBeenCalledWith("organization"));
    expect(client.getQueryData(["auth", "me"])).toEqual(admin);
    expect(client.getQueryData(["setup", "status"])).toEqual({ needs_setup: false });
    // Progress is saved as soon as the admin is signed in.
    await waitFor(() =>
      expect(requests(fetchMock, "PUT", "/api/setup/progress")).toEqual([
        { step: "organization", skipped: [] },
      ]),
    );
  });

  it("saves progress and won't move on with unsaved settings", async () => {
    const fetchMock = fakeServer();
    vi.stubGlobal("fetch", fetchMock);
    const { onStepChange } = renderWizard("collection");

    const ports = await screen.findByLabelText("NetFlow and IPFIX ports");
    const next = screen.getByRole("button", { name: "Next" });
    expect(next).toBeEnabled();

    fireEvent.change(ports, { target: { value: "9995" } });
    expect(next).toBeDisabled();
    expect(screen.getByText("Save your changes to continue.")).toBeInTheDocument();

    fireEvent.change(ports, { target: { value: "2055\n4739" } });
    expect(next).toBeEnabled();
    // The sFlow ports count as unsaved changes too.
    const sflow = screen.getByLabelText("sFlow ports");
    fireEvent.change(sflow, { target: { value: "" } });
    expect(next).toBeDisabled();
    fireEvent.change(sflow, { target: { value: "6343" } });
    expect(next).toBeEnabled();
    fireEvent.click(next);
    expect(onStepChange).toHaveBeenCalledWith("reference-data");
    await waitFor(() =>
      expect(requests(fetchMock, "PUT", "/api/setup/progress")).toEqual([
        { step: "reference-data", skipped: [] },
      ]),
    );

    // Back keeps the skipped steps and saves the earlier step.
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(onStepChange).toHaveBeenLastCalledWith("organization");
  });

  it("estimates the disk space on the collection step once flows arrive", async () => {
    vi.stubGlobal("fetch", fakeServer());
    renderWizard("collection");
    expect(await screen.findByText(/appears here once flows arrive/)).toBeInTheDocument();
    cleanup();

    vi.stubGlobal("fetch", fakeServer({ storage: storageReport() }));
    renderWizard("collection");
    const card = await screen.findByRole("region", { name: "Storage" });
    expect(await within(card).findByText("70.6 GB")).toBeInTheDocument();
  });

  it("waits for a device and lets the admin skip the step", async () => {
    const fetchMock = fakeServer();
    vi.stubGlobal("fetch", fetchMock);
    const { onStepChange } = renderWizard("device");

    expect(await screen.findByText("Waiting for the first flows…")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
    expect(screen.getByText(/Without an approved device/)).toBeInTheDocument();
    // The MikroTik guide shows this server's address.
    await pickOption("Device type", "MikroTik RouterOS");
    expect(await screen.findAllByText(/192\.0\.2\.10/)).not.toHaveLength(0);

    fireEvent.click(screen.getByRole("button", { name: "Skip for now" }));
    expect(onStepChange).toHaveBeenCalledWith("interfaces");
    await waitFor(() =>
      expect(requests(fetchMock, "PUT", "/api/setup/progress")).toEqual([
        { step: "interfaces", skipped: ["device"] },
      ]),
    );
  });

  it("shows pending devices and moves on once one is approved", async () => {
    vi.stubGlobal(
      "fetch",
      fakeServer({ devices: [device({ id: 2, address: "192.0.2.2", status: "pending" })] }),
    );
    renderWizard("device");
    expect(await screen.findByRole("button", { name: "Approve 192.0.2.2" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
  });

  it("clears a skipped step once it is done", async () => {
    const fetchMock = fakeServer({
      devices: [device({ id: 1, status: "approved", name: "Edge router" })],
    });
    vi.stubGlobal("fetch", fetchMock);
    const { onStepChange } = renderWizard("device", {
      saved: progress({ step: "device", skipped: ["device", "interfaces"], completed: true }),
    });

    expect(await screen.findByText("Edge router")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Skip for now" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(onStepChange).toHaveBeenCalledWith("interfaces");
    await waitFor(() =>
      expect(requests(fetchMock, "PUT", "/api/setup/progress")).toEqual([
        { step: "interfaces", skipped: ["interfaces"] },
      ]),
    );
  });

  it("asks to confirm suggested interface roles", async () => {
    vi.stubGlobal(
      "fetch",
      fakeServer({
        devices: [device({ id: 1, status: "approved", name: "Edge router" })],
        interfaces: [suggestedWAN],
      }),
    );
    renderWizard("interfaces");

    expect(await screen.findByRole("button", { name: /Accept all suggestions/ })).toBeVisible();
    expect(screen.getByText("Edge router")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();
    expect(await screen.findByText("1 suggested role is not confirmed.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Skip for now" })).toBeEnabled();
  });

  it("moves on once every role is confirmed", async () => {
    vi.stubGlobal(
      "fetch",
      fakeServer({
        devices: [device({ id: 1, status: "approved", name: "Edge router" })],
        interfaces: [deviceInterface({ role: "wan", role_source: "manual" })],
      }),
    );
    const { onStepChange } = renderWizard("interfaces");
    await waitFor(() => expect(screen.getByRole("button", { name: "Next" })).toBeEnabled());
    expect(screen.queryByRole("button", { name: "Skip for now" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(onStepChange).toHaveBeenCalledWith("done");
  });

  it("doesn't ask for roles of devices that derive direction from addresses", async () => {
    vi.stubGlobal(
      "fetch",
      fakeServer({
        devices: [device({ id: 1, status: "approved", name: "Home", direction_from: "addresses" })],
        interfaces: [suggestedWAN],
      }),
    );
    const { onStepChange } = renderWizard("interfaces");
    expect(await screen.findByText(/only the Ignore role matters/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Next" })).toBeEnabled());
    expect(screen.queryByRole("button", { name: "Skip for now" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(onStepChange).toHaveBeenCalledWith("done");
  });

  it("finishes setup", async () => {
    const fetchMock = fakeServer();
    vi.stubGlobal("fetch", fetchMock);
    const { onFinished, client } = renderWizard("done", {
      saved: progress({ step: "done", skipped: ["device"] }),
    });

    expect(await screen.findByText("You skipped adding a device", { exact: false })).toBeVisible();
    expect(await screen.findByText("UDP 2055, 4739")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Finish setup" }));
    await waitFor(() => expect(onFinished).toHaveBeenCalled());
    expect(requests(fetchMock, "POST", "/api/setup/complete")).toHaveLength(1);
    expect(client.getQueryData<SetupProgress>(["setup", "progress"])?.completed).toBe(true);
  });
});
