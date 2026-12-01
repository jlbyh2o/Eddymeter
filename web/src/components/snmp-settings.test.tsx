import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { SNMPSettings } from "@/lib/snmp";
import { device } from "@/test/devices";
import { serverSetup } from "@/test/exporter-setup";
import { SNMPSettingsCard } from "./snmp-settings";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

const router = device({ id: 7, name: "Edge", status: "approved", address: "192.0.2.1" });

const unconfigured: SNMPSettings = {
  configured: false,
  enabled: false,
  version: "",
  port: 0,
  target: "",
  security_level: "",
  username: "",
  auth_protocol: "",
  priv_protocol: "",
  community_set: false,
  auth_key_set: false,
  priv_key_set: false,
  last_poll: null,
  last_success: null,
  last_error: "",
  interfaces: 0,
  next_poll: null,
  interval_seconds: 900,
  detected: null,
  updated_at: null,
};

const savedV3: SNMPSettings = {
  ...unconfigured,
  configured: true,
  enabled: true,
  version: "v3",
  port: 161,
  security_level: "authPriv",
  username: "eddymeter",
  auth_protocol: "SHA-256",
  priv_protocol: "AES",
  auth_key_set: true,
  priv_key_set: true,
  last_poll: new Date(Date.now() - 5 * 60_000).toISOString(),
  last_success: new Date(Date.now() - 20 * 60_000).toISOString(),
  last_error: "no response from 192.0.2.1:161 after 3 tries of 2s each",
  interfaces: 4,
  updated_at: "2026-06-01T12:00:00Z",
};

/** A fetch mock that answers the SNMP API with settings and records requests. */
function snmpFetch(settings: SNMPSettings, other?: (path: string, init?: RequestInit) => Response) {
  return vi.fn(async (path: string, init?: RequestInit) => {
    const url = new URL(path, "https://eddymeter.test");
    if (url.pathname === "/api/devices/7/snmp" && (init?.method ?? "GET") === "GET") {
      return Response.json(settings);
    }
    if (url.pathname === "/api/exporter-setup") {
      return Response.json(serverSetup);
    }
    return other?.(url.pathname, init) ?? Response.json({ error: "not found" }, { status: 404 });
  });
}

function body(fetchMock: ReturnType<typeof snmpFetch>, path: string, method: string) {
  const call = fetchMock.mock.calls.find(([p, init]) => p === path && init?.method === method);
  return call ? JSON.parse(call[1]?.body as string) : undefined;
}

describe("SNMPSettingsCard", () => {
  it("shows viewers the poll status without the form", async () => {
    vi.stubGlobal("fetch", snmpFetch(savedV3));
    renderWithQuery(<SNMPSettingsCard device={router} canManage={false} />);
    expect(await screen.findByText("The latest poll failed")).toBeInTheDocument();
    expect(screen.getByText(/no response from 192\.0\.2\.1:161/)).toBeInTheDocument();
    expect(screen.getByText(/Polling every 15 minutes/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("tells viewers when SNMP isn't set up", async () => {
    vi.stubGlobal("fetch", snmpFetch(unconfigured));
    renderWithQuery(<SNMPSettingsCard device={router} canManage={false} />);
    expect(await screen.findByText("SNMP is not set up for this device.")).toBeInTheDocument();
  });

  it("saves new v2c settings", async () => {
    const fetchMock = snmpFetch(unconfigured, () =>
      Response.json({
        ...unconfigured,
        configured: true,
        enabled: true,
        version: "v2c",
        community_set: true,
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<SNMPSettingsCard device={router} canManage />);

    fireEvent.click(await screen.findByRole("button", { name: "Save" }));
    expect(await screen.findByText("Enter the community.")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Community"), { target: { value: "s3cret" } });
    fireEvent.change(screen.getByLabelText("Port"), { target: { value: "1161" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(body(fetchMock, "/api/devices/7/snmp", "PUT")).toBeDefined());
    expect(body(fetchMock, "/api/devices/7/snmp", "PUT")).toMatchObject({
      enabled: true,
      version: "v2c",
      community: "s3cret",
      port: 1161,
      target: "",
    });
  });

  it("tests stored v3 settings without asking for the keys again", async () => {
    const fetchMock = snmpFetch(savedV3, (path) =>
      path === "/api/devices/7/snmp/test"
        ? Response.json({
            interfaces: [
              { ifindex: 1, name: "ether1", description: "ISP uplink", speed: 1_000_000_000 },
              { ifindex: 7, name: "bridge", description: "", speed: 0 },
            ],
          })
        : Response.json({ error: "not found" }, { status: 404 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<SNMPSettingsCard device={router} canManage />);

    expect(await screen.findByLabelText("User name")).toHaveValue("eddymeter");
    expect(screen.getAllByText("Set. Leave empty to keep it.")).toHaveLength(2);
    fireEvent.click(screen.getByRole("button", { name: "Test" }));

    const table = await screen.findByRole("table", { name: "Interfaces found" });
    expect(within(table).getByText("ISP uplink")).toBeInTheDocument();
    expect(within(table).getByText("1 Gb/s")).toBeInTheDocument();
    expect(screen.getByText("The device answered: 2 interfaces.")).toBeInTheDocument();
    expect(body(fetchMock, "/api/devices/7/snmp/test", "POST")).toMatchObject({
      version: "v3",
      username: "eddymeter",
      auth_key: "",
      priv_key: "",
    });
  });

  it("shows why a test failed", async () => {
    vi.stubGlobal(
      "fetch",
      snmpFetch(savedV3, () =>
        Response.json({ error: "the device rejected the SNMPv3 credentials" }, { status: 422 }),
      ),
    );
    renderWithQuery(<SNMPSettingsCard device={router} canManage />);
    fireEvent.click(await screen.findByRole("button", { name: "Test" }));
    expect(await screen.findByText("The test failed")).toBeInTheDocument();
    expect(screen.getByText("the device rejected the SNMPv3 credentials")).toBeInTheDocument();
  });

  it("shows RouterOS commands for a MikroTik router", async () => {
    const fetchMock = snmpFetch(unconfigured, (path) =>
      path === "/api/exporter-setup/scripts/mikrotik/snmp"
        ? Response.json({
            address: "192.0.2.10",
            setup: '/snmp community add name="s3cret" addresses=192.0.2.10/32\n',
            restrict:
              "/snmp community set [find default=yes] addresses=127.0.0.1/32 write-access=no\n",
            undo: '/snmp community remove [find name="s3cret"]\n',
            verify: "/snmp print\n",
            placeholders: false,
          })
        : Response.json({ error: "not found" }, { status: 404 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<SNMPSettingsCard device={{ ...router, vendor_hint: "MikroTik" }} canManage />);
    fireEvent.change(await screen.findByLabelText("Community"), { target: { value: "s3cret" } });
    expect(await screen.findByRole("region", { name: "SNMP setup commands" })).toHaveTextContent(
      "addresses=192.0.2.10/32",
    );
    await waitFor(() =>
      expect(body(fetchMock, "/api/exporter-setup/scripts/mikrotik/snmp", "POST")).toMatchObject({
        address: "192.0.2.10",
        community: "s3cret",
        device_id: router.id,
      }),
    );
  });

  it("hides the RouterOS commands for other devices", async () => {
    vi.stubGlobal("fetch", snmpFetch(unconfigured));
    renderWithQuery(<SNMPSettingsCard device={router} canManage />);
    expect(await screen.findByRole("button", { name: "Save" })).toBeInTheDocument();
    expect(
      screen.queryByRole("region", { name: "MikroTik RouterOS SNMP commands" }),
    ).not.toBeInTheDocument();
  });
});
