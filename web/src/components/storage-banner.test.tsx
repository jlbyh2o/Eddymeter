import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { StorageReport } from "@/lib/storage";
import { storageReport } from "@/test/storage";
import { StorageBanner } from "./storage-banner";

afterEach(() => {
  vi.unstubAllGlobals();
});

async function renderBanner(response: Response) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => response),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createRouter({
    routeTree: createRootRoute({ component: StorageBanner }),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  await vi.waitFor(() => expect(client.isFetching()).toBe(0));
}

function report(overrides: Partial<StorageReport>) {
  return Response.json(storageReport(overrides));
}

describe("StorageBanner", () => {
  it("warns when the projection exceeds the free space", async () => {
    await renderBanner(
      report({
        disk: { path: "/", free_bytes: 50e9, total_bytes: 400e9 },
        warnings: ["projection_exceeds_free"],
      }),
    );
    expect(await screen.findByText("Flow data may run out of disk space.")).toBeInTheDocument();
    expect(
      screen.getByText(
        "At the current flow rate, the retention settings need about 62.6 GB more disk space. 50.0 GB is free, and 40.0 GB of it should stay free.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Review retention and storage" })).toHaveAttribute(
      "href",
      "/settings#storage",
    );
  });

  it("warns when the disk is almost full", async () => {
    await renderBanner(
      report({
        disk: { path: "/", free_bytes: 4e9, total_bytes: 100e9 },
        warnings: ["low_free_space"],
      }),
    );
    expect(
      await screen.findByText(
        "The ClickHouse data disk is almost full: 4.00 GB of 100 GB is free.",
      ),
    ).toBeInTheDocument();
  });

  it("stays hidden when all is well", async () => {
    await renderBanner(report({}));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("stays hidden when the disk use can't be read", async () => {
    await renderBanner(Response.json({ error: "unreachable" }, { status: 503 }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
