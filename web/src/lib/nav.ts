import type { LinkProps } from "@tanstack/react-router";
import type { Role } from "./auth";

/** A link in the app's main navigation. */
export interface NavItem {
  to: NonNullable<LinkProps["to"]>;
  label: string;
  /** Roles that see the link; omit for everyone. */
  roles?: Role[];
}

/**
 * The main navigation, in display order. To add a page, create its route
 * under src/routes/_app/ and add an entry here.
 */
export const navItems: NavItem[] = [
  { to: "/", label: "Dashboard" },
  { to: "/explore", label: "Explore" },
  { to: "/devices", label: "Devices" },
  { to: "/subnet-labels", label: "Subnet labels" },
  { to: "/users", label: "Users", roles: ["admin"] },
  { to: "/audit-log", label: "Audit log", roles: ["admin"] },
  // Viewers see the settings read-only, including where exporters send flows.
  { to: "/settings", label: "Settings" },
];

/** Returns the navigation items a user with role may see. */
export function visibleNavItems(items: NavItem[], role: Role): NavItem[] {
  return items.filter((item) => !item.roles || item.roles.includes(role));
}
