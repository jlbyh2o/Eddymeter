import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { DeviceInterface } from "@/lib/interfaces";
import { deviceInterface, suggestedWAN } from "@/test/interfaces";
import { InterfaceRoles } from "./interface-roles";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return { client, ...render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>) };
}

const unassigned = deviceInterface({ ifindex: 7, traffic_share: 0.25 });
const confirmedLAN = deviceInterface({
  ifindex: 9,
  name: "Office",
  display_name: "Office",
  role: "lan",
  role_source: "manual",
});

/** Stubs fetch: GETs return the list; other requests go to onWrite. */
function stubAPI(
  list: DeviceInterface[],
  onWrite: (path: string, init: RequestInit) => unknown = () => ({}),
) {
  const fetchMock = vi.fn(async (path: string, init: RequestInit = {}) => {
    if (!init.method || init.method === "GET") {
      return Response.json({ interfaces: list });
    }
    return Response.json(onWrite(path, init));
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function writes(fetchMock: ReturnType<typeof stubAPI>) {
  return (fetchMock.mock.calls as unknown as [string, RequestInit | undefined][])
    .filter(([, init]) => init?.method && init.method !== "GET")
    .map(([path, init]) => ({ path, method: init?.method, body: init?.body }));
}

describe("InterfaceRoles", () => {
  it("shows what SNMP reports and doesn't warn about interfaces without traffic", async () => {
    stubAPI([
      deviceInterface({
        ifindex: 1,
        name: "Uplink",
        display_name: "Uplink",
        snmp_name: "ether1",
        snmp_description: "Fiber to the ISP",
        snmp_speed: 1_000_000_000,
        role: "wan",
        role_source: "manual",
      }),
      deviceInterface({
        ifindex: 5,
        display_name: "ether5",
        snmp_name: "ether5",
        flows: 0,
        bytes: 0,
        traffic_share: 0,
        first_seen: null,
        last_seen: null,
      }),
    ]);
    renderWithQuery(<InterfaceRoles deviceId={1} canManage={false} />);
    expect(await screen.findByText("ether1 · Fiber to the ISP · 1 Gb/s")).toBeInTheDocument();
    expect(screen.getByText("ether5")).toBeInTheDocument();
    expect(screen.getByText("No traffic yet")).toBeInTheDocument();
    expect(screen.getByText("No role needed until it has traffic")).toBeInTheDocument();
    expect(
      screen.queryByText("Totals may be wrong until every interface has a role."),
    ).not.toBeInTheDocument();
  });

  it("warns until every interface has a confirmed role", async () => {
    stubAPI([suggestedWAN, unassigned, confirmedLAN]);
    renderWithQuery(<InterfaceRoles deviceId={1} canManage />);
    expect(
      await screen.findByText("Totals may be wrong until every interface has a role."),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/1 interface has no role, and 1 suggested role is not confirmed\./),
    ).toBeInTheDocument();
    expect(screen.getByText("No role")).toBeInTheDocument();
    expect(screen.getByText("Confirmed")).toBeInTheDocument();
  });

  it("explains why an interface has no suggestion", async () => {
    stubAPI([
      deviceInterface({ ifindex: 20, public_share: null }),
      deviceInterface({ ifindex: 21, public_share: 0.5 }),
    ]);
    renderWithQuery(<InterfaceRoles deviceId={1} canManage />);
    expect(await screen.findByText(/too little IPv4 traffic to tell/)).toBeInTheDocument();
    expect(screen.getByText(/a mix of public and private addresses/)).toBeInTheDocument();
  });

  it("does not warn when every role is confirmed, or when asked not to", async () => {
    stubAPI([confirmedLAN]);
    const { unmount } = renderWithQuery(<InterfaceRoles deviceId={1} canManage />);
    await screen.findByText("Confirmed");
    expect(screen.queryByText(/Totals may be wrong/)).not.toBeInTheDocument();
    unmount();

    stubAPI([unassigned]);
    renderWithQuery(<InterfaceRoles deviceId={1} canManage warn={false} />);
    await screen.findByText("No role");
    expect(screen.queryByText(/Totals may be wrong/)).not.toBeInTheDocument();
  });

  it("shows a suggestion with its reason and accepts it", async () => {
    const fetchMock = stubAPI([suggestedWAN], () => ({ ...suggestedWAN, role_source: "manual" }));
    const { client } = renderWithQuery(<InterfaceRoles deviceId={1} canManage />);
    // The device's health depends on roles.
    const healthKey = ["devices", 1, "health"];
    client.setQueryData(healthKey, { status: "warning" });
    expect(await screen.findByText("Suggested")).toBeInTheDocument();
    expect(
      screen.getByText(
        "WAN (92% of IPv4 traffic on this interface is to or from public addresses)",
      ),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Accept WAN for Interface 1" }));
    await waitFor(() =>
      expect(writes(fetchMock)).toEqual([
        { path: "/api/devices/1/interfaces/1/role", method: "PUT", body: '{"role":"wan"}' },
      ]),
    );
    await waitFor(() => expect(client.getQueryState(healthKey)?.isInvalidated).toBe(true));
  });

  it("accepts all suggestions", async () => {
    const fetchMock = stubAPI([suggestedWAN, unassigned], () => ({
      accepted: 1,
      interfaces: [{ ...suggestedWAN, role_source: "manual" }, unassigned],
    }));
    renderWithQuery(<InterfaceRoles deviceId={3} canManage />);
    fireEvent.click(await screen.findByRole("button", { name: /Accept all suggestions/ }));
    await waitFor(() =>
      expect(writes(fetchMock)).toEqual([
        { path: "/api/devices/3/accept-role-suggestions", method: "POST", body: undefined },
      ]),
    );
  });

  it("renames an interface inline", async () => {
    const fetchMock = stubAPI([unassigned], (_path, init) => ({
      ...unassigned,
      ...JSON.parse(String(init.body)),
    }));
    renderWithQuery(<InterfaceRoles deviceId={1} canManage />);
    const input = await screen.findByLabelText("Name of interface 7");

    // Invalid names are caught before calling the server.
    fireEvent.change(input, { target: { value: "router" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(await screen.findByText(/reserved for the device itself/)).toHaveAttribute(
      "role",
      "alert",
    );
    expect(writes(fetchMock)).toEqual([]);

    // Escape restores the saved name.
    fireEvent.keyDown(input, { key: "Escape" });
    expect(input).toHaveValue("");

    fireEvent.change(input, { target: { value: " Guest Wi-Fi " } });
    fireEvent.blur(input);
    await waitFor(() =>
      expect(writes(fetchMock)).toEqual([
        { path: "/api/devices/1/interfaces/7", method: "PATCH", body: '{"name":"Guest Wi-Fi"}' },
      ]),
    );
  });

  it("hides the editing controls from viewers", async () => {
    stubAPI([suggestedWAN, confirmedLAN]);
    renderWithQuery(<InterfaceRoles deviceId={1} canManage={false} />);
    expect(await screen.findByText("Office")).toBeInTheDocument();
    expect(screen.getByText(/An admin needs to confirm them/)).toBeInTheDocument();
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("explains when there are no interfaces yet", async () => {
    stubAPI([]);
    renderWithQuery(<InterfaceRoles deviceId={1} canManage />);
    expect(await screen.findByText(/No interfaces yet/)).toBeInTheDocument();
  });
});
