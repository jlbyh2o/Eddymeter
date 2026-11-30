import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { User } from "@/lib/auth";
import { AppShell } from "./app-shell";

function renderShell(user: User) {
  const rootRoute = createRootRoute({
    component: () => (
      <AppShell user={user}>
        <p>page content</p>
      </AppShell>
    ),
  });
  const router = createRouter({
    routeTree: rootRoute,
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

const base: User = {
  id: 1,
  username: "alice",
  display_name: "Alice",
  role: "viewer",
  created_at: "2026-01-01T00:00:00Z",
  last_login_at: null,
};

describe("AppShell", () => {
  it("shows the page, the user, and the navigation", async () => {
    renderShell(base);
    expect(await screen.findByText("page content")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Alice/ })).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Explore" })).toBeInTheDocument();
  });

  it("hides user management from viewers", async () => {
    renderShell(base);
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).queryByRole("link", { name: "Users" })).not.toBeInTheDocument();
  });

  it("shows user management to admins", async () => {
    renderShell({ ...base, role: "admin" });
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Users" })).toBeInTheDocument();
  });
});
