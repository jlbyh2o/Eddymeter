import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type * as React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { type SubnetLabel, subnetLabelsQueryOptions } from "@/lib/subnet-labels";
import { SubnetLabelDialog } from "./subnet-label-dialogs";
import { SubnetLookup } from "./subnet-lookup";

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWithQuery(ui: React.ReactElement) {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
  return client;
}

function type(label: string, value: string) {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
}

function requests(fetchMock: ReturnType<typeof vi.fn>) {
  return fetchMock.mock.calls.map((call) => {
    const [path, init] = call as unknown as [string, RequestInit | undefined];
    return {
      path,
      method: init?.method ?? "GET",
      body: init?.body ? JSON.parse(init.body as string) : undefined,
    };
  });
}

const accounting: SubnetLabel = {
  id: 7,
  name: "Accounting",
  description: "Second floor",
  internal: true,
  cidrs: ["10.0.20.0/24", "2001:db8:20::/48"],
  created_at: "2026-11-30T12:00:00Z",
  updated_at: "2026-11-30T12:00:00Z",
};

describe("SubnetLabelDialog", () => {
  it("adds a label with several networks", async () => {
    const fetchMock = vi.fn(async () => Response.json(accounting, { status: 201 }));
    vi.stubGlobal("fetch", fetchMock);
    const onOpenChange = vi.fn();
    renderWithQuery(<SubnetLabelDialog open onOpenChange={onOpenChange} />);

    type("Name", "Accounting");
    type("Networks", "10.0.20.0/24\n\n2001:db8:20::/48, 10.0.20.0/24");
    fireEvent.click(screen.getByRole("button", { name: "Add label" }));

    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(requests(fetchMock)[0]).toEqual({
      path: "/api/subnet-labels",
      method: "POST",
      body: {
        name: "Accounting",
        description: "",
        internal: true,
        cidrs: ["10.0.20.0/24", "2001:db8:20::/48"],
      },
    });
  });

  it("requires a network", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(<SubnetLabelDialog open onOpenChange={vi.fn()} />);

    type("Name", "Accounting");
    fireEvent.click(screen.getByRole("button", { name: "Add label" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Add at least one network.");
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("edits a label, starting from its values", async () => {
    const fetchMock = vi.fn(async () => Response.json({ ...accounting, name: "Finance" }));
    vi.stubGlobal("fetch", fetchMock);
    const onOpenChange = vi.fn();
    renderWithQuery(<SubnetLabelDialog label={accounting} open onOpenChange={onOpenChange} />);

    expect(screen.getByLabelText("Networks")).toHaveValue("10.0.20.0/24\n2001:db8:20::/48");
    type("Name", "Finance");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(requests(fetchMock)[0]).toEqual({
      path: "/api/subnet-labels/7",
      method: "PATCH",
      body: {
        name: "Finance",
        description: "Second floor",
        internal: true,
        cidrs: ["10.0.20.0/24", "2001:db8:20::/48"],
      },
    });
  });

  it("adds a label that isn't internal", async () => {
    const fetchMock = vi.fn(async () =>
      Response.json({ ...accounting, internal: false }, { status: 201 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const onOpenChange = vi.fn();
    renderWithQuery(<SubnetLabelDialog open onOpenChange={onOpenChange} />);

    expect(screen.getByLabelText("Internal network")).toBeChecked();
    type("Name", "Partner VPN");
    type("Networks", "192.168.77.0/24");
    fireEvent.click(screen.getByLabelText("Internal network"));
    fireEvent.click(screen.getByRole("button", { name: "Add label" }));

    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(requests(fetchMock)[0]?.body).toEqual({
      name: "Partner VPN",
      description: "",
      internal: false,
      cidrs: ["192.168.77.0/24"],
    });
  });

  it("edits a label's internal flag, starting from its value", async () => {
    const fetchMock = vi.fn(async () => Response.json(accounting));
    vi.stubGlobal("fetch", fetchMock);
    const onOpenChange = vi.fn();
    renderWithQuery(
      <SubnetLabelDialog
        label={{ ...accounting, internal: false }}
        open
        onOpenChange={onOpenChange}
      />,
    );

    expect(screen.getByLabelText("Internal network")).not.toBeChecked();
    fireEvent.click(screen.getByLabelText("Internal network"));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
    expect(requests(fetchMock)[0]?.body).toMatchObject({ internal: true });
  });

  it("shows the server's error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json(
          { error: '10.0.20.0/24 already belongs to the subnet label "Office"' },
          { status: 409 },
        ),
      ),
    );
    const onOpenChange = vi.fn();
    renderWithQuery(<SubnetLabelDialog open onOpenChange={onOpenChange} />);

    type("Name", "Accounting");
    type("Networks", "10.0.20.0/24");
    fireEvent.click(screen.getByRole("button", { name: "Add label" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("already belongs");
    expect(onOpenChange).not.toHaveBeenCalled();
  });
});

describe("SubnetLookup", () => {
  it("shows the label and the other networks the address is within", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json({
          address: "10.0.20.15",
          matches: [
            { label_id: 7, name: "Accounting", cidr: "10.0.20.0/24" },
            { label_id: 1, name: "Office", cidr: "10.0.0.0/8" },
          ],
        }),
      ),
    );
    renderWithQuery(<SubnetLookup />);

    type("Test an address", "10.0.20.15");
    fireEvent.click(screen.getByRole("button", { name: "Look up" }));

    expect(await screen.findByText(/is labeled/)).toHaveTextContent(
      "10.0.20.15 is labeled Accounting (via 10.0.20.0/24)",
    );
    expect(screen.getByText(/Also within/)).toHaveTextContent("Also within: Office (10.0.0.0/8)");
  });

  it("refreshes the result when labels change", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(Response.json({ address: "10.0.20.15", matches: [] }))
      .mockResolvedValueOnce(
        Response.json({
          address: "10.0.20.15",
          matches: [{ label_id: 7, name: "Accounting", cidr: "10.0.20.0/24" }],
        }),
      );
    vi.stubGlobal("fetch", fetchMock);
    const client = renderWithQuery(<SubnetLookup />);

    type("Test an address", "10.0.20.15");
    fireEvent.click(screen.getByRole("button", { name: "Look up" }));
    expect(await screen.findByText(/has no label/)).toBeInTheDocument();

    await client.invalidateQueries({ queryKey: subnetLabelsQueryOptions.queryKey });
    expect(await screen.findByText(/is labeled/)).toHaveTextContent("Accounting");
  });

  it("says when an address has no label", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ address: "192.0.2.1", matches: [] })),
    );
    renderWithQuery(<SubnetLookup />);

    type("Test an address", "192.0.2.1");
    fireEvent.click(screen.getByRole("button", { name: "Look up" }));

    expect(await screen.findByText(/has no label/)).toHaveTextContent("192.0.2.1 has no label.");
  });
});
