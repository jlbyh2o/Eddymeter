import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { DeviceHealth } from "@/lib/device-health";
import { device } from "@/test/devices";
import { DeviceHealthCard, HealthIndicator } from "./device-health";

// jsdom has no canvas.
vi.mock("echarts/core", () => ({
  use: () => {},
  init: () => ({ setOption: () => {}, resize: () => {}, dispose: () => {} }),
}));

afterEach(() => {
  vi.unstubAllGlobals();
});

function report(overrides: Partial<DeviceHealth> = {}): DeviceHealth {
  return {
    status: "warning",
    reasons: ["No interface is marked WAN."],
    device: device({
      id: 1,
      name: "Edge",
      status: "approved",
      live: {
        since: "2026-06-01T11:00:00Z",
        packets: 100,
        bytes: 10_000,
        flows: 900,
        decode_errors: 3,
        unsupported: 0,
        template_misses: 2,
        dropped_sets: 1,
        rejected_templates: 0,
        queue_drops: 0,
        last_error: "can't decode a packet: short set",
        last_error_at: "2026-06-01T12:04:00Z",
      },
    }),
    flow_rate: [{ time: "2026-06-01T12:00:00Z", flows_per_second: 3 }],
    sampling_rates: [
      {
        rate: 1000,
        records: 1200,
        first_seen: "2026-06-01T10:00:00Z",
        last_seen: "2026-06-01T12:05:00Z",
      },
      {
        rate: 1,
        records: 3,
        first_seen: "2026-06-01T01:00:00Z",
        last_seen: "2026-06-01T02:00:00Z",
      },
    ],
    hints: [
      {
        kind: "no_wan",
        severity: "warning",
        title: "No interface is marked WAN.",
        detail: "Mark the interfaces that face the internet as WAN.",
        interfaces: [],
      },
      {
        kind: "overlapping_devices",
        severity: "warning",
        title: "About 40% of conversations are also reported by Core Switch.",
        detail: "Reports over both devices count them twice.",
        interfaces: [],
        other_device_id: 2,
      },
      {
        kind: "sampling_mixed",
        severity: "note",
        title: "Recent records use different sampling rates.",
        detail: "Some devices sample each interface at its own rate.",
        interfaces: [],
      },
    ],
    checked_at: "2026-06-01T12:05:00Z",
    since: "2026-06-01T11:05:00Z",
    checks_failed: false,
    dismissed_prefixes: [],
    ...overrides,
  };
}

async function renderCard(body: DeviceHealth, canManage = false) {
  const fetchMock = vi.fn(async () => Response.json(body));
  vi.stubGlobal("fetch", fetchMock);
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => <DeviceHealthCard deviceId={1} canManage={canManage} />,
    }),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await screen.findByText("Collection");
  return fetchMock;
}

describe("HealthIndicator", () => {
  it("shows a dash for devices without health", () => {
    render(<HealthIndicator health={undefined} />);
    expect(screen.getByText("—")).toBeInTheDocument();
  });

  it("shows OK without a tooltip", () => {
    render(<HealthIndicator health={{ status: "ok", reasons: [] }} />);
    expect(screen.getByRole("img", { name: "Health: OK" })).toHaveTextContent("OK");
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("lists the reasons in its label and tooltip", async () => {
    render(
      <HealthIndicator
        health={{
          status: "not_receiving",
          reasons: ["No packets received for 3 hours.", "No interface is marked WAN."],
        }}
      />,
    );
    const trigger = screen.getByRole("button", {
      name: "Health: Not receiving. No packets received for 3 hours. No interface is marked WAN.",
    });
    expect(trigger).toHaveTextContent("Not receiving");
    fireEvent.focus(trigger);
    expect(await screen.findByText("No packets received for 3 hours.")).toBeInTheDocument();
  });
});

describe("DeviceHealthCard", () => {
  it("shows collection counters, sampling rates, and hints", async () => {
    const fetchMock = await renderCard(report());
    expect(fetchMock).toHaveBeenCalledWith("/api/devices/1/health", expect.anything());

    expect(screen.getByText("Warning")).toBeInTheDocument();
    const collection = screen.getByRole("region", { name: "Collection" });
    expect(within(collection).getByText("Decode errors").nextSibling).toHaveTextContent("3");
    expect(within(collection).getByText("can't decode a packet: short set")).toBeInTheDocument();

    expect(screen.getByText("1 in 1,000")).toBeInTheDocument();
    expect(screen.getByText("Unsampled")).toBeInTheDocument();
    expect(
      screen.getByRole("img", { name: "Flow records per second over the last 24 hours" }),
    ).toBeInTheDocument();

    const hints = screen.getByRole("region", { name: "Counting checks" });
    expect(
      within(hints).getByText("Mark the interfaces that face the internet as WAN."),
    ).toBeInTheDocument();
    // Role hints link to the interfaces section; sampling hints don't.
    const roleLinks = within(hints).getAllByRole("link", { name: "Interface roles" });
    expect(roleLinks).toHaveLength(2);
    expect(roleLinks[0]).toHaveAttribute("href", "#interfaces");
    expect(within(hints).getByRole("link", { name: "The other device" })).toHaveAttribute(
      "href",
      "/devices/2",
    );
    expect(within(hints).getByLabelText("Note")).toBeInTheDocument();
  });

  it("says when the checks found nothing or couldn't run", async () => {
    await renderCard(report({ status: "ok", reasons: [], hints: [] }));
    expect(screen.getByText("No problems found in the last hour's traffic.")).toBeInTheDocument();
  });

  it("doesn't claim the traffic is fine before the checks run", async () => {
    await renderCard(
      report({ status: "ok", reasons: [], hints: [], checked_at: null, since: null }),
    );
    expect(screen.getByText("The traffic checks haven't run yet.")).toBeInTheDocument();
  });

  it("reports failed checks", async () => {
    await renderCard(report({ hints: [], checks_failed: true }));
    expect(screen.getByText(/The traffic checks couldn't run/)).toBeInTheDocument();
    expect(
      screen.queryByText("No problems found in the last hour's traffic."),
    ).not.toBeInTheDocument();
  });

  it("shows only collection for a device that isn't approved", async () => {
    await renderCard(
      report({
        status: "ok",
        reasons: [],
        device: device({ status: "pending" }),
        flow_rate: null,
        sampling_rates: [],
        hints: [],
        checked_at: null,
        since: null,
      }),
    );
    expect(screen.getByRole("region", { name: "Collection" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Counting checks" })).not.toBeInTheDocument();
    expect(
      screen.getByText("Error counters appear while the device is sending."),
    ).toBeInTheDocument();
  });
});

describe("public LAN prefix suggestions", () => {
  const lanHint = {
    kind: "public_lan_prefixes" as const,
    severity: "warning" as const,
    title: "Traffic of 2001:db8:1:2::/64 counts as transit.",
    detail: "Add it as an internal network.",
    interfaces: [],
    prefixes: [
      {
        prefix: "2001:db8:1:2::/64",
        bytes: 5_000_000,
        share: 0.42,
        label_name: "LAN IPv6 2001:db8:1:2::/64",
      },
    ],
  };
  const withHint = (overrides: Partial<DeviceHealth> = {}) =>
    report({
      reasons: [lanHint.title],
      device: device({ id: 1, name: "Home", status: "approved", direction_from: "addresses" }),
      hints: [lanHint],
      ...overrides,
    });

  it("lets admins add a suggested prefix as an internal network", async () => {
    const fetchMock = await renderCard(withHint(), true);
    const list = screen.getByRole("list", { name: "Suggested internal networks" });
    expect(within(list).getByText("2001:db8:1:2::/64")).toBeInTheDocument();
    expect(within(list).getByText("42% of traffic")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Subnet labels" })).toHaveAttribute(
      "href",
      "/subnet-labels",
    );

    fireEvent.click(
      screen.getByRole("button", { name: "Add 2001:db8:1:2::/64 as an internal network" }),
    );
    await vi.waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/subnet-labels",
        expect.objectContaining({ method: "POST" }),
      ),
    );
    const calls = fetchMock.mock.calls as unknown as [string, RequestInit][];
    const call = calls.find((c) => c[0] === "/api/subnet-labels");
    expect(JSON.parse(call?.[1].body as string)).toEqual({
      name: "LAN IPv6 2001:db8:1:2::/64",
      description: "Added from the health check of Home.",
      internal: true,
      cidrs: ["2001:db8:1:2::/64"],
    });
  });

  it("lets admins dismiss a suggestion and suggest it again", async () => {
    const fetchMock = await renderCard(
      withHint({ dismissed_prefixes: ["2001:db8:1:9::/64"] }),
      true,
    );
    fireEvent.click(screen.getByRole("button", { name: "Dismiss 2001:db8:1:2::/64" }));
    await vi.waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        "/api/devices/1/dismissed-prefixes",
        expect.objectContaining({ method: "POST", body: '{"prefix":"2001:db8:1:2::/64"}' }),
      ),
    );

    expect(screen.getByText("Dismissed internal-network suggestions:")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Suggest 2001:db8:1:9::/64 again" }));
    await vi.waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        `/api/devices/1/dismissed-prefixes/${encodeURIComponent("2001:db8:1:9::/64")}`,
        expect.objectContaining({ method: "DELETE" }),
      ),
    );
  });

  it("shows viewers the suggestions without the buttons", async () => {
    await renderCard(withHint({ dismissed_prefixes: ["2001:db8:1:9::/64"] }));
    expect(screen.getByText("2001:db8:1:2::/64")).toBeInTheDocument();
    expect(screen.getByText("42% of traffic")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /internal network/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Dismiss/ })).not.toBeInTheDocument();
    expect(screen.queryByText("Dismissed internal-network suggestions:")).not.toBeInTheDocument();
  });
});
