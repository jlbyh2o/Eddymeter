import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { device } from "@/test/devices";
import { PendingDevices } from "./pending-devices";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

const pending = device({ id: 7, address: "192.0.2.7", packet_rate: 12.4 });

describe("PendingDevices", () => {
  it("shows the address, protocol, and packet rate", () => {
    renderWithQuery(<PendingDevices devices={[pending]} canManage />);
    expect(screen.getByText("192.0.2.7")).toBeInTheDocument();
    expect(screen.getByText("IPFIX")).toBeInTheDocument();
    expect(screen.getByText("12/s")).toBeInTheDocument();
  });

  it("hides the actions from viewers", () => {
    renderWithQuery(<PendingDevices devices={[pending]} canManage={false} />);
    expect(screen.queryByRole("button", { name: /Approve/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Ignore/ })).not.toBeInTheDocument();
  });

  it("shows the empty message", () => {
    renderWithQuery(
      <PendingDevices devices={[]} canManage emptyMessage="Waiting for the first flows…" />,
    );
    expect(screen.getByText("Waiting for the first flows…")).toBeInTheDocument();
  });

  it("approves a device with a name", async () => {
    const approved = { ...pending, status: "approved", name: "Main router" };
    const fetchMock = vi.fn(async () => Response.json(approved));
    vi.stubGlobal("fetch", fetchMock);
    const onApproved = vi.fn();
    renderWithQuery(<PendingDevices devices={[pending]} canManage onApproved={onApproved} />);

    fireEvent.click(screen.getByRole("button", { name: "Approve 192.0.2.7" }));
    // A blank name is caught before calling the server.
    fireEvent.change(await screen.findByLabelText("Device name"), { target: { value: "   " } });
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Enter a name for the device.");
    expect(fetchMock).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText("Device name"), { target: { value: "Main router" } });
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));

    await waitFor(() => expect(onApproved).toHaveBeenCalledWith(approved));
    const [path, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/devices/7/approve");
    expect(init.method).toBe("POST");
    expect(JSON.parse(init.body as string)).toEqual({ name: "Main router" });
  });

  it("shows the server's error when approval fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json({ error: "another device already has that name" }, { status: 409 }),
      ),
    );
    renderWithQuery(<PendingDevices devices={[pending]} canManage />);
    fireEvent.click(screen.getByRole("button", { name: "Approve 192.0.2.7" }));
    fireEvent.change(await screen.findByLabelText("Device name"), { target: { value: "Edge" } });
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "another device already has that name",
    );
  });

  it("ignores a device", async () => {
    const fetchMock = vi.fn(async () => Response.json({ ...pending, status: "ignored" }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<PendingDevices devices={[pending]} canManage />);
    fireEvent.click(screen.getByRole("button", { name: "Ignore 192.0.2.7" }));
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const [path, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/devices/7/ignore");
    expect(init.method).toBe("POST");
  });
});
