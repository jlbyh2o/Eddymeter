import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { User } from "@/lib/auth";
import { setTheme, THEME_STORAGE_KEY } from "@/lib/theme";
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
  two_factor_enabled: false,
};

describe("AppShell", () => {
  afterEach(() => {
    setTheme("system");
    localStorage.clear();
  });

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

  it("links to the documentation from the user menu", async () => {
    renderShell(base);
    fireEvent.click(await screen.findByRole("button", { name: /Alice/ }));
    const link = await screen.findByRole("menuitem", { name: "Documentation" });
    expect(link).toHaveAttribute("href", "https://jlbyh2o.github.io/Eddymeter/");
    expect(link).toHaveAttribute("target", "_blank");
  });

  it("switches the theme from the user menu and remembers it", async () => {
    renderShell(base);
    fireEvent.click(await screen.findByRole("button", { name: /Alice/ }));
    const system = await screen.findByRole("menuitemradio", { name: "System" });
    expect(system).toHaveAttribute("aria-checked", "true");

    fireEvent.click(screen.getByRole("menuitemradio", { name: "Dark" }));
    expect(document.documentElement).toHaveClass("dark");
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("dark");
    expect(await screen.findByRole("menuitemradio", { name: "Dark" })).toHaveAttribute(
      "aria-checked",
      "true",
    );

    fireEvent.click(screen.getByRole("menuitemradio", { name: "Light" }));
    expect(document.documentElement).not.toHaveClass("dark");
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("light");
  });

  it("collapses and expands the sidebar and remembers the choice", async () => {
    renderShell(base);
    const collapse = await screen.findByRole("button", { name: "Collapse sidebar" });
    fireEvent.click(collapse);
    expect(localStorage.getItem("eddymeter-sidebar-collapsed")).toBe("1");
    const expand = await screen.findByRole("button", { name: "Expand sidebar" });
    fireEvent.click(expand);
    expect(localStorage.getItem("eddymeter-sidebar-collapsed")).toBe("0");
  });

  it("switches themes from the sidebar quick toggle", async () => {
    renderShell(base);
    const group = await screen.findByRole("group", { name: "Color theme" });
    fireEvent.click(within(group).getByRole("button", { name: "Dark" }));
    expect(document.documentElement).toHaveClass("dark");
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("dark");
  });
});
