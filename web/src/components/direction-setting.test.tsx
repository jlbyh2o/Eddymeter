import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { DeviceGuide } from "@/lib/device-guides/registry";
import { device } from "@/test/devices";
import { pickOption } from "@/test/select";
import { DirectionSetting } from "./direction-setting";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

/** A guide for a device type whose records don't carry usable interfaces. */
const singleInterfaceGuide: DeviceGuide = {
  id: "capture-box",
  label: "Capture Box",
  group: "router",
  vendorHint: "CaptureBox",
  protocols: ["NetFlow v9"],
  defaultPort: 2055,
  summary: "Sends NetFlow v9 from one capture interface.",
  snmp: ["Not supported."],
  docs: "exporters/netflow",
  verification: { status: "vendor-docs", versions: "1.0" },
  directionFrom: "addresses",
  kind: "steps",
  setup: ["Turn on flow export."],
  check: ["Look at the status page."],
  undo: ["Turn off flow export."],
};

const box = device({ id: 9, name: "Box", status: "approved", vendor_hint: "CaptureBox" });

function directionRequests(fetchMock: ReturnType<typeof vi.fn>) {
  return fetchMock.mock.calls
    .filter(([path]) => path === "/api/devices/9/direction")
    .map(([, init]) => ({
      method: (init as RequestInit).method,
      body: JSON.parse((init as RequestInit).body as string),
    }));
}

describe("DirectionSetting", () => {
  it("suggests addresses when the device's guide recommends them, and switches in one click", async () => {
    const fetchMock = vi.fn(async () => Response.json({ ...box, direction_from: "addresses" }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<DirectionSetting device={box} guide={singleInterfaceGuide} canManage />);

    expect(screen.getByRole("status")).toHaveTextContent("Capture Box doesn't report interfaces");
    fireEvent.click(screen.getByRole("button", { name: "Use addresses" }));

    await waitFor(() =>
      expect(directionRequests(fetchMock)).toEqual([
        { method: "PUT", body: { direction_from: "addresses" } },
      ]),
    );
  });

  it("doesn't suggest anything once the device uses addresses, or without the guide's advice", () => {
    vi.stubGlobal("fetch", vi.fn());
    const { unmount } = renderWithQuery(
      <DirectionSetting
        device={{ ...box, direction_from: "addresses" }}
        guide={singleInterfaceGuide}
        canManage
      />,
    );
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(screen.getByText(/Internal addresses are private/)).toBeInTheDocument();
    unmount();

    const { directionFrom: _, ...plainGuide } = singleInterfaceGuide;
    renderWithQuery(<DirectionSetting device={box} guide={plainGuide} canManage />);
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });

  it("lets an admin pick the setting", async () => {
    const fetchMock = vi.fn(async () => Response.json({ ...box, direction_from: "addresses" }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<DirectionSetting device={box} guide={undefined} canManage />);

    await pickOption("Direction from", "Addresses");

    await waitFor(() =>
      expect(directionRequests(fetchMock)).toEqual([
        { method: "PUT", body: { direction_from: "addresses" } },
      ]),
    );
  });

  it("shows viewers the setting and the suggestion without controls", () => {
    vi.stubGlobal("fetch", vi.fn());
    renderWithQuery(
      <DirectionSetting device={box} guide={singleInterfaceGuide} canManage={false} />,
    );

    expect(screen.getByText("Interface roles")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("An admin can change it.");
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
  });
});
