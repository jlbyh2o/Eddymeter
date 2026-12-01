import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { mikrotik } from "@/lib/device-guides/guides/mikrotik";
import { netflow } from "@/lib/device-guides/guides/netflow";
import { sflow } from "@/lib/device-guides/guides/sflow";
import type { DeviceGuide } from "@/lib/device-guides/registry";
import { exporterSetupFetch } from "@/test/exporter-setup";
import { DeviceGuideView, GuideText } from "./device-guide";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

function requestedPaths(fetchMock: ReturnType<typeof exporterSetupFetch>): string[] {
  return fetchMock.mock.calls.map(([path]) => path);
}

describe("DeviceGuideView with a script guide", () => {
  it("shows commands for the server's first address and the suggested port", async () => {
    const fetchMock = exporterSetupFetch();
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<DeviceGuideView guide={mikrotik} />);

    const setup = await screen.findByRole("region", { name: "Setup commands" });
    expect(setup).toHaveTextContent("dst-address=192.0.2.10 port=2055 version=ipfix");
    expect(screen.getByRole("region", { name: "Undo" })).toHaveTextContent(
      "remove [find dst-address=192.0.2.10]",
    );
    expect(screen.getByRole("region", { name: "Check the configuration" })).toHaveTextContent(
      "/ip traffic-flow print",
    );
    expect(screen.getByText("active-flow-timeout=1m")).toBeInTheDocument();
    expect(requestedPaths(fetchMock)).toContain(
      "/api/exporter-setup/scripts/mikrotik?address=192.0.2.10&port=2055",
    );
  });

  it("copies the setup commands", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    renderWithQuery(<DeviceGuideView guide={mikrotik} />);

    const setup = await screen.findByRole("region", { name: "Setup commands" });
    fireEvent.click(within(setup).getByRole("button", { name: "Copy setup commands" }));
    await waitFor(() =>
      expect(writeText).toHaveBeenCalledWith(
        "/ip traffic-flow target add dst-address=192.0.2.10 port=2055 version=ipfix\n",
      ),
    );
    expect(await within(setup).findByText("Copied")).toBeInTheDocument();
  });

  it("tells the user to copy by hand when the clipboard is unavailable", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    vi.stubGlobal("navigator", {
      ...navigator,
      clipboard: { writeText: vi.fn(async () => Promise.reject(new Error("denied"))) },
    });
    renderWithQuery(<DeviceGuideView guide={mikrotik} />);

    const setup = await screen.findByRole("region", { name: "Setup commands" });
    fireEvent.click(within(setup).getByRole("button", { name: "Copy setup commands" }));
    expect(await within(setup).findByRole("status")).toHaveTextContent(
      "Select the text and copy it",
    );
  });

  it("uses an address the admin types and shows the server's error for a bad one", async () => {
    const fetchMock = exporterSetupFetch();
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<DeviceGuideView guide={mikrotik} />);
    await screen.findByRole("region", { name: "Setup commands" });

    fireEvent.click(screen.getByRole("button", { name: "Enter another address" }));
    const input = screen.getByLabelText("Eddymeter address");
    fireEvent.change(input, { target: { value: "198.51.100.20" } });
    await waitFor(() =>
      expect(screen.getByRole("region", { name: "Setup commands" })).toHaveTextContent(
        "dst-address=198.51.100.20 port=2055",
      ),
    );

    fireEvent.change(input, { target: { value: "127.0.0.1" } });
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "a loopback address can't be reached from other devices",
    );

    fireEvent.click(screen.getByRole("button", { name: "Pick one of this server's addresses" }));
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
    expect(screen.getByRole("region", { name: "Setup commands" })).toHaveTextContent(
      "dst-address=192.0.2.10",
    );
  });

  it("warns when Eddymeter isn't receiving flows on the address", async () => {
    const base = exporterSetupFetch();
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init?: RequestInit) => {
        const response = await base(path, init);
        if (path.startsWith("/api/exporter-setup/scripts/mikrotik")) {
          return Response.json({ ...(await response.json()), listening: false });
        }
        return response;
      }),
    );
    renderWithQuery(<DeviceGuideView guide={mikrotik} />);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Eddymeter isn't receiving flows on 192.0.2.10 port 2055",
    );
  });

  it("shows an error when the server's addresses can't be loaded", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: "internal error" }, { status: 500 })),
    );
    renderWithQuery(<DeviceGuideView guide={mikrotik} />);
    expect(await screen.findByRole("alert")).toHaveTextContent("internal error");
  });
});

describe("DeviceGuideView with a steps guide", () => {
  it("fills in the address and the guide's own port", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceGuideView guide={sflow} />);

    const setup = await screen.findByRole("region", { name: "Set up the device" });
    expect(setup).toHaveTextContent("address 192.0.2.10 and UDP port 6343");
    expect(screen.getByRole("region", { name: "Undo" })).toHaveTextContent(
      "Remove the sFlow receiver 192.0.2.10 port 6343",
    );
    expect(screen.getByRole("region", { name: "SNMP (optional)" })).toHaveTextContent(
      "for 192.0.2.10 only",
    );
  });

  it("suggests the server's NetFlow port for a NetFlow guide", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceGuideView guide={netflow} />);
    expect(await screen.findByRole("region", { name: "Set up the device" })).toHaveTextContent(
      "UDP port 2055",
    );
  });

  it("rejects a typed address that isn't an IP address", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceGuideView guide={netflow} />);
    await screen.findByRole("region", { name: "Set up the device" });
    fireEvent.click(screen.getByRole("button", { name: "Enter another address" }));
    fireEvent.change(screen.getByLabelText("Eddymeter address"), { target: { value: "foo" } });
    expect(await screen.findByRole("alert")).toHaveTextContent('"foo" is not an IP address.');
    expect(screen.queryByRole("region", { name: "Set up the device" })).not.toBeInTheDocument();
  });

  it("uses an address the admin types", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceGuideView guide={netflow} />);
    await screen.findByRole("region", { name: "Set up the device" });
    fireEvent.click(screen.getByRole("button", { name: "Enter another address" }));
    fireEvent.change(screen.getByLabelText("Eddymeter address"), {
      target: { value: "198.51.100.20" },
    });
    await waitFor(() =>
      expect(screen.getByRole("region", { name: "Set up the device" })).toHaveTextContent(
        "address 198.51.100.20",
      ),
    );
  });
});

describe("guide summary", () => {
  const untested: DeviceGuide = {
    ...netflow,
    id: "example",
    label: "Example OS",
    verification: { status: "vendor-docs", versions: "Example OS 2.0" },
  };

  it("shows the verification status, linking to the problem form", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceGuideView guide={untested} />);
    const badge = screen.getByRole("link", {
      name: "Based on vendor documentation for Example OS 2.0, untested",
    });
    const url = new URL(badge.getAttribute("href") ?? "");
    expect(url.origin + url.pathname).toBe("https://github.com/jlbyh2o/Eddymeter/issues/new");
    expect(url.searchParams.get("template")).toBe("device-guide-problem.yml");
    expect(url.searchParams.get("guide")).toBe("Example OS");
    expect(screen.getByRole("link", { name: "Full guide" })).toHaveAttribute(
      "href",
      "https://jlbyh2o.github.io/Eddymeter/devices",
    );
  });

  it("says MikroTik RouterOS is tested on hardware", () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceGuideView guide={mikrotik} />);
    expect(screen.getByRole("link", { name: /^Tested on hardware/ })).toBeInTheDocument();
  });

  it("has no badge for generic guides, but still a problem link", () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    renderWithQuery(<DeviceGuideView guide={sflow} />);
    expect(screen.queryByRole("link", { name: /Tested|untested/ })).not.toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Report a problem with this guide" }),
    ).toBeInTheDocument();
  });
});

describe("GuideText", () => {
  it("renders code, bold text, and placeholders", () => {
    const { container } = render(
      <p>
        <GuideText
          text="Set **Collector** to `{address}:{port}`, then save."
          target={{ address: "192.0.2.10", port: 2055 }}
        />
      </p>,
    );
    expect(container.querySelector("strong")).toHaveTextContent("Collector");
    expect(container.querySelector("code")).toHaveTextContent("192.0.2.10:2055");
    expect(container).toHaveTextContent("Set Collector to 192.0.2.10:2055, then save.");
  });
});
