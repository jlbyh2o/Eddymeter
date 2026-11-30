import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { exporterSetupFetch } from "@/test/exporter-setup";
import { MikroTikSetupHelper } from "./mikrotik-setup-helper";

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

describe("MikroTikSetupHelper", () => {
  it("shows commands for the server's first address and the suggested port", async () => {
    const fetchMock = exporterSetupFetch();
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<MikroTikSetupHelper />);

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
      "/api/exporter-setup/mikrotik?address=192.0.2.10&port=2055",
    );
  });

  it("copies the setup commands", async () => {
    vi.stubGlobal("fetch", exporterSetupFetch());
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    renderWithQuery(<MikroTikSetupHelper />);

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
    renderWithQuery(<MikroTikSetupHelper />);

    const setup = await screen.findByRole("region", { name: "Setup commands" });
    fireEvent.click(within(setup).getByRole("button", { name: "Copy setup commands" }));
    expect(await within(setup).findByRole("status")).toHaveTextContent(
      "Select the text and copy it",
    );
  });

  it("uses an address the admin types and shows the server's error for a bad one", async () => {
    const fetchMock = exporterSetupFetch();
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<MikroTikSetupHelper />);
    await screen.findByRole("region", { name: "Setup commands" });

    fireEvent.click(screen.getByRole("button", { name: "Enter another address" }));
    const input = screen.getByLabelText("Flowalyzer address");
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

  it("warns when Flowalyzer isn't receiving flows on the address", async () => {
    const base = exporterSetupFetch();
    vi.stubGlobal(
      "fetch",
      vi.fn(async (path: string, init?: RequestInit) => {
        const response = await base(path, init);
        if (path.startsWith("/api/exporter-setup/mikrotik")) {
          return Response.json({ ...(await response.json()), listening: false });
        }
        return response;
      }),
    );
    renderWithQuery(<MikroTikSetupHelper />);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Flowalyzer isn't receiving flows on 192.0.2.10 port 2055",
    );
  });

  it("shows an error when the server's addresses can't be loaded", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: "internal error" }, { status: 500 })),
    );
    renderWithQuery(<MikroTikSetupHelper />);
    expect(await screen.findByRole("alert")).toHaveTextContent("internal error");
  });
});
