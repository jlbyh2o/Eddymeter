import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { device } from "@/test/devices";
import { exporterSetupFetch, serverSetup } from "@/test/exporter-setup";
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

describe("DeviceSetup", () => {
  it("shows general guidance and lets an admin mark the device as MikroTik", async () => {
    const fetchMock = exporterSetupFetch(async () =>
      Response.json({ ...router, vendor_hint: "MikroTik" }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<DeviceSetup device={router} canManage />);

    expect(await screen.findByText("192.0.2.10")).toBeInTheDocument();
    expect(screen.getByText("2001:db8::10")).toBeInTheDocument();
    expect(screen.getByText("2055 or 4739")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Mark as MikroTik" }));
    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith("/api/devices/7/vendor", expect.anything()),
    );
    const call = fetchMock.mock.calls.find(([path]) => path === "/api/devices/7/vendor");
    const init = call?.[1] as RequestInit;
    expect(init.method).toBe("PUT");
    expect(JSON.parse(init.body as string)).toEqual({ vendor_hint: "MikroTik" });
  });

  it("shows the MikroTik helper for a MikroTik device", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceSetup device={{ ...router, vendor_hint: "MikroTik" }} canManage />);
    expect(screen.getByText("MikroTik RouterOS setup")).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "Setup commands" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Not a MikroTik router" })).toBeInTheDocument();
  });

  it("hides the vendor buttons from viewers", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(
      <DeviceSetup device={{ ...router, vendor_hint: "MikroTik" }} canManage={false} />,
    );
    expect(await screen.findByRole("region", { name: "Setup commands" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Not a MikroTik router" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Mark as MikroTik" })).not.toBeInTheDocument();
  });
});

describe("AddDevicePanel", () => {
  it("switches between the MikroTik helper and general guidance", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<AddDevicePanel />);
    expect(await screen.findByRole("region", { name: "Setup commands" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Other devices" }));
    expect(screen.getByRole("button", { name: "Other devices" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    expect(await screen.findByText("2055 or 4739")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Setup commands" })).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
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
    fireEvent.click(screen.getByRole("button", { name: "Other devices" }));
    expect(await screen.findAllByText("2055 or 4739")).toHaveLength(2);
    expect(screen.queryByText(/6343/, { selector: "dd" })).not.toBeInTheDocument();
  });
});
