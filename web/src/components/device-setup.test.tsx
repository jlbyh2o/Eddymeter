import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { device } from "@/test/devices";
import { exporterSetupFetch, serverSetup } from "@/test/exporter-setup";
import { pickOption } from "@/test/select";
import { AddDevicePanel } from "./add-device";
import { DeviceSetup } from "./device-setup";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

const router = device({ id: 7, name: "Edge", status: "approved" });

function body(fetchMock: ReturnType<typeof exporterSetupFetch>, path: string): unknown {
  const call = fetchMock.mock.calls.findLast(([p]) => p === path);
  return call ? JSON.parse((call[1] as RequestInit).body as string) : undefined;
}

describe("DeviceSetup", () => {
  it("shows general guidance and lets an admin set the device type", async () => {
    const fetchMock = exporterSetupFetch(async () =>
      Response.json({ ...router, vendor_hint: "MikroTik" }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<DeviceSetup device={router} canManage />);

    expect(screen.getByRole("combobox", { name: "Device type" })).toHaveTextContent(
      "Other or unknown",
    );
    expect(await screen.findByRole("region", { name: "Set up the device" })).toHaveTextContent(
      "address 192.0.2.10 and UDP port 2055",
    );

    await pickOption("Device type", "MikroTik RouterOS");
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith("/api/devices/7/vendor", expect.anything()),
    );
    const call = fetchMock.mock.calls.find(([path]) => path === "/api/devices/7/vendor");
    const init = call?.[1] as RequestInit;
    expect(init.method).toBe("PUT");
    expect(JSON.parse(init.body as string)).toEqual({ vendor_hint: "MikroTik" });
  });

  it("shows the sFlow guide for an sFlow device", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceSetup device={{ ...router, protocol: "sFlow" }} canManage={false} />);
    expect(await screen.findByRole("region", { name: "Set up the device" })).toHaveTextContent(
      "UDP port 6343",
    );
  });

  it("shows the MikroTik guide for a MikroTik device", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceSetup device={{ ...router, vendor_hint: "MikroTik" }} canManage />);
    expect(screen.getByText("MikroTik RouterOS setup")).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "Setup commands" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Device type" })).toHaveTextContent(
      "MikroTik RouterOS",
    );
  });

  it("clears the vendor hint when an admin picks Other or unknown", async () => {
    const fetchMock = exporterSetupFetch(async () => Response.json(router));
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<DeviceSetup device={{ ...router, vendor_hint: "MikroTik" }} canManage />);
    await pickOption("Device type", "Other or unknown");
    await waitFor(() =>
      expect(body(fetchMock, "/api/devices/7/vendor")).toEqual({ vendor_hint: "" }),
    );
  });

  it("clears a vendor hint that matches no guide", async () => {
    const fetchMock = exporterSetupFetch(async () => Response.json(router));
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<DeviceSetup device={{ ...router, vendor_hint: "Cisco" }} canManage />);
    await pickOption("Device type", "Other or unknown");
    await waitFor(() =>
      expect(body(fetchMock, "/api/devices/7/vendor")).toEqual({ vendor_hint: "" }),
    );
  });

  it("suggests the type detected over SNMP and sets it in one click", async () => {
    const fetchMock = exporterSetupFetch(async () =>
      Response.json({ ...router, vendor_hint: "EdgeOS" }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(
      <DeviceSetup
        device={router}
        canManage
        detected={{
          vendor: "Ubiquiti EdgeOS",
          guide: "edgeos",
          sys_object_id: "1.3.6.1.4.1.41112.1.5",
          sys_descr: "EdgeOS v2.0.9-hotfix.7",
        }}
      />,
    );
    // Detection never changes the type by itself.
    expect(fetchMock).not.toHaveBeenCalledWith("/api/devices/7/vendor", expect.anything());
    fireEvent.click(await screen.findByRole("button", { name: /^Set type to .*EdgeOS/ }));
    await waitFor(() =>
      expect(body(fetchMock, "/api/devices/7/vendor")).toEqual({ vendor_hint: "EdgeOS" }),
    );
  });

  it("hides the device type picker from viewers", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(
      <DeviceSetup device={{ ...router, vendor_hint: "MikroTik" }} canManage={false} />,
    );
    expect(await screen.findByRole("region", { name: "Setup commands" })).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Device type" })).not.toBeInTheDocument();
  });
});

describe("AddDevicePanel", () => {
  it("shows the guide for the device type picked", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<AddDevicePanel />);
    expect(screen.getByRole("combobox", { name: "Device type" })).toHaveTextContent(
      "Choose your device",
    );
    expect(screen.queryByRole("region", { name: "Setup commands" })).not.toBeInTheDocument();

    await pickOption("Device type", "MikroTik RouterOS");
    expect(await screen.findByRole("region", { name: "Setup commands" })).toBeInTheDocument();

    await pickOption("Device type", "Other device (NetFlow or IPFIX)");
    expect(await screen.findByRole("region", { name: "Set up the device" })).toHaveTextContent(
      "UDP port 2055",
    );
    expect(screen.queryByRole("region", { name: "Setup commands" })).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("groups the device types by kind", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<AddDevicePanel />);
    fireEvent.click(screen.getByRole("combobox", { name: "Device type" }));
    expect(await screen.findByRole("group", { name: "Routers and firewalls" })).toHaveTextContent(
      "MikroTik RouterOS",
    );
    const generic = screen.getByRole("group", { name: "Generic" });
    expect(generic).toHaveTextContent("Other device (NetFlow or IPFIX)");
    expect(generic).toHaveTextContent("Other device (sFlow)");
  });

  it("names the ports that could not be opened and doesn't offer them", async () => {
    const problem = "UDP port 6343 is already in use by another program.";
    const server = exporterSetupFetch();
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init?: RequestInit) =>
        path === "/api/exporter-setup"
          ? Response.json({
              ...serverSetup,
              ports: [2055, 4739],
              sflow_ports: [],
              listen_problems: [problem],
            })
          : server(path, init),
      ),
    );
    renderWithQuery(<AddDevicePanel />);
    expect(await screen.findByRole("alert")).toHaveTextContent(problem);
    await pickOption("Device type", "Other device (sFlow)");
    // The sFlow guide falls back to a port that is open.
    const setup = await screen.findByRole("region", { name: "Set up the device" });
    expect(setup).toHaveTextContent("UDP port 2055");
    expect(setup).not.toHaveTextContent("6343");
  });
});
