import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { SetupProgress } from "@/lib/setup-wizard";
import { SetupBanner } from "./setup-banner";

afterEach(() => {
  vi.unstubAllGlobals();
});

function progress(overrides: Partial<SetupProgress> = {}): SetupProgress {
  return {
    step: "done",
    skipped: [],
    completed: true,
    completed_at: "2026-06-01T12:00:00Z",
    ...overrides,
  };
}

function renderBanner(saved: SetupProgress) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  client.setQueryData(["setup", "progress"], saved);
  const router = createRouter({
    routeTree: createRootRoute({ component: SetupBanner }),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return client;
}

describe("SetupBanner", () => {
  it("links back to the first skipped step", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json(progress({ skipped: ["device"] }))),
    );
    renderBanner(progress({ skipped: ["device", "interfaces"] }));
    expect(
      await screen.findByText(
        "Setup isn't finished: add a device that sends flows and confirm interface roles.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Finish setup" })).toHaveAttribute(
      "href",
      "/setup?step=device",
    );
  });

  it("is hidden when nothing was skipped", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json(progress())),
    );
    renderBanner(progress());
    await waitFor(() => expect(screen.queryByText(/Setup isn't finished/)).toBeNull());
  });

  it("can be dismissed", async () => {
    const fetchMock = vi.fn(async (_path: string, init?: RequestInit) =>
      Response.json(init?.method === "PUT" ? progress() : progress({ skipped: ["interfaces"] })),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderBanner(progress({ skipped: ["interfaces"] }));
    fireEvent.click(await screen.findByRole("button", { name: "Dismiss" }));
    await waitFor(() => expect(screen.queryByText(/Setup isn't finished/)).toBeNull());
    const put = fetchMock.mock.calls.find(([, init]) => init?.method === "PUT");
    expect(put?.[0]).toBe("/api/setup/progress");
    expect(JSON.parse(put?.[1]?.body as string)).toEqual({ step: "done", skipped: [] });
  });
});
