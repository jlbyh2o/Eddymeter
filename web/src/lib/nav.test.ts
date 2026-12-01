import { describe, expect, it } from "vitest";
import { type NavItem, navItems, visibleNavGroups, visibleNavItems } from "./nav";

describe("visibleNavItems", () => {
  const items: NavItem[] = [
    { to: "/", label: "Home", group: "monitor" },
    { to: "/users", label: "Users", group: "admin", roles: ["admin"] },
  ];

  it("shows admin-only items to admins", () => {
    expect(visibleNavItems(items, "admin").map((i) => i.label)).toEqual(["Home", "Users"]);
  });

  it("hides admin-only items from viewers", () => {
    expect(visibleNavItems(items, "viewer").map((i) => i.label)).toEqual(["Home"]);
  });

  it("starts with the dashboard, the home page", () => {
    expect(navItems[0]).toEqual({ to: "/", label: "Dashboard", group: "monitor" });
  });

  it("keeps user management admin-only in the real navigation", () => {
    expect(visibleNavItems(navItems, "viewer").some((i) => i.to === "/users")).toBe(false);
  });

  it("keeps the audit log admin-only", () => {
    expect(visibleNavItems(navItems, "viewer").some((i) => i.to === "/audit-log")).toBe(false);
    expect(visibleNavItems(navItems, "admin").some((i) => i.to === "/audit-log")).toBe(true);
  });

  it("shows subnet labels to viewers, who can read them", () => {
    expect(visibleNavItems(navItems, "viewer").some((i) => i.to === "/subnet-labels")).toBe(true);
  });

  it("shows the settings to viewers, who see them read-only", () => {
    expect(visibleNavItems(navItems, "viewer").some((i) => i.to === "/settings")).toBe(true);
  });

  it("groups items into Monitor, Network, and Administration sections", () => {
    expect(
      visibleNavGroups(navItems, "admin").map((g) => [g.id, g.items.map((i) => i.to)]),
    ).toEqual([
      ["monitor", ["/", "/explore"]],
      ["network", ["/devices", "/subnet-labels"]],
      ["admin", ["/users", "/audit-log", "/settings"]],
    ]);
    expect(
      visibleNavGroups(navItems, "viewer").map((g) => [g.id, g.items.map((i) => i.to)]),
    ).toEqual([
      ["monitor", ["/", "/explore"]],
      ["network", ["/devices", "/subnet-labels"]],
      ["admin", ["/settings"]],
    ]);
  });
});
