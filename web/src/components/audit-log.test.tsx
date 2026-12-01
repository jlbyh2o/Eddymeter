import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AuditEntry, AuditPage } from "@/lib/audit-log";
import { AuditLog } from "./audit-log";

afterEach(() => {
  vi.unstubAllGlobals();
});

function entry(id: number, overrides: Partial<AuditEntry> = {}): AuditEntry {
  return {
    id,
    time: "2026-11-30T12:00:00Z",
    actor_id: 1,
    actor_name: "admin",
    client_addr: "192.0.2.10",
    action: "device.approve",
    target_type: "device",
    target_id: "3",
    summary: `Approved device 192.0.2.1 as "Edge ${id}"`,
    ...overrides,
  };
}

/** Serves /api/audit-log from pages keyed by cursor, and /api/users. */
function auditFetch(pages: Record<string, AuditPage>) {
  return vi.fn(async (path: string) => {
    const url = new URL(path, "https://flowalyzer.test");
    if (url.pathname === "/api/users") {
      return Response.json({ users: [{ id: 1, username: "admin" }] });
    }
    const page = pages[url.searchParams.get("cursor") ?? ""];
    return page ? Response.json(page) : Response.json({ error: "not found" }, { status: 404 });
  });
}

function auditRequests(fetchMock: ReturnType<typeof auditFetch>): URLSearchParams[] {
  return fetchMock.mock.calls
    .map(([path]) => new URL(path, "https://flowalyzer.test"))
    .filter((url) => url.pathname === "/api/audit-log")
    .map((url) => url.searchParams);
}

function renderAuditLog() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <AuditLog />
    </QueryClientProvider>,
  );
}

describe("AuditLog", () => {
  it("lists entries newest first and loads older pages", async () => {
    const fetchMock = auditFetch({
      "": { entries: [entry(3), entry(2)], next_cursor: "c1" },
      c1: {
        entries: [
          entry(1, {
            action: "auth.login_failed",
            actor_id: null,
            actor_name: "mallory",
            target_type: "",
            target_id: "",
            summary: "Sign-in failed: wrong username or password",
          }),
        ],
        next_cursor: "",
      },
    });
    vi.stubGlobal("fetch", fetchMock);
    renderAuditLog();

    expect(await screen.findByText(/"Edge 3"/)).toBeInTheDocument();
    const [, first, second] = screen.getAllByRole("row") as [HTMLElement, HTMLElement, HTMLElement];
    expect(within(first).getByText(/Edge 3/)).toBeInTheDocument();
    expect(within(first).getByText("device.approve")).toBeInTheDocument();
    expect(within(first).getByText(/device 3/)).toBeInTheDocument();
    expect(within(first).getByText("192.0.2.10")).toBeInTheDocument();
    expect(within(second).getByText(/Edge 2/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Show older entries" }));
    expect(await screen.findByText("mallory")).toBeInTheDocument();
    expect(screen.getByText("auth.login_failed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Show older entries" })).toBeNull();

    const requests = auditRequests(fetchMock);
    expect(requests[0]?.get("cursor")).toBeNull();
    expect(requests[0]?.get("limit")).toBe("50");
    expect(requests[1]?.get("cursor")).toBe("c1");
  });

  it("filters by user and action", async () => {
    const fetchMock = auditFetch({ "": { entries: [], next_cursor: "" } });
    vi.stubGlobal("fetch", fetchMock);
    renderAuditLog();
    expect(await screen.findByText("No entries yet.")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("User"), { target: { value: "alice" } });
    await waitFor(() => expect(auditRequests(fetchMock).at(-1)?.get("actor")).toBe("alice"));
    expect(await screen.findByText("No entries match these filters.")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("combobox", { name: "Action" }));
    const option = await screen.findByRole("option", { name: "Devices" });
    // The select picks an option on pointer release, as a real click does.
    fireEvent.pointerDown(option);
    fireEvent.mouseDown(option);
    fireEvent.pointerUp(option);
    fireEvent.mouseUp(option);
    fireEvent.click(option);
    await waitFor(() => expect(auditRequests(fetchMock).at(-1)?.get("action")).toBe("device."));
    expect(auditRequests(fetchMock).at(-1)?.get("actor")).toBe("alice");

    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    await waitFor(() => expect(screen.getByLabelText("User")).toHaveValue(""));
    expect(await screen.findByText("No entries yet.")).toBeInTheDocument();
  });

  it("shows errors", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: "database is down" }, { status: 500 })),
    );
    renderAuditLog();
    expect(await screen.findByText("database is down")).toBeInTheDocument();
  });
});
