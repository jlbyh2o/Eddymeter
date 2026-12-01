import type { LinkProps } from "@tanstack/react-router";
import type { Role } from "./auth";

/** A link in the app's main navigation. */
export interface NavItem {
  to: NonNullable<LinkProps["to"]>;
  label: string;
  /** The sidebar section the link is listed in. */
  group: NavGroupId;
  /** Roles that see the link; omit for everyone. */
  roles?: Role[];
}

export type NavGroupId = "monitor" | "network" | "admin";

export interface NavGroup {
  id: NavGroupId;
  label: string;
  items: NavItem[];
}

/**
 * The main navigation, in display order. To add a page, create its route
 * under src/routes/_app/ and add an entry here.
 */
export const navItems: NavItem[] = [
  { to: "/", label: "Dashboard", group: "monitor" },
  { to: "/explore", label: "Explore", group: "monitor" },
  { to: "/devices", label: "Devices", group: "network" },
  { to: "/subnet-labels", label: "Subnet labels", group: "network" },
  { to: "/users", label: "Users", group: "admin", roles: ["admin"] },
  { to: "/audit-log", label: "Audit log", group: "admin", roles: ["admin"] },
  // Viewers see the settings read-only, including where exporters send flows.
  { to: "/settings", label: "Settings", group: "admin" },
];

const groupOrder: { id: NavGroupId; label: string }[] = [
  { id: "monitor", label: "Monitor" },
  { id: "network", label: "Network" },
  { id: "admin", label: "Administration" },
];

/** Returns the navigation items a user with role may see. */
export function visibleNavItems(items: NavItem[], role: Role): NavItem[] {
  return items.filter((item) => !item.roles || item.roles.includes(role));
}

/** Groups visible navigation items into sidebar sections, omitting empty groups. */
export function visibleNavGroups(items: NavItem[], role: Role): NavGroup[] {
  const visible = visibleNavItems(items, role);
  return groupOrder
    .map((group) => ({
      ...group,
      items: visible.filter((item) => item.group === group.id),
    }))
    .filter((group) => group.items.length > 0);
}
