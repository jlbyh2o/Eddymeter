import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import {
  BookOpenIcon,
  ChevronsUpDownIcon,
  CompassIcon,
  KeyRoundIcon,
  LayoutDashboardIcon,
  LogOutIcon,
  type LucideIcon,
  MenuIcon,
  MonitorIcon,
  MoonIcon,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
  RouterIcon,
  ScrollTextIcon,
  SettingsIcon,
  SunIcon,
  TagsIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";
import type * as React from "react";
import { useEffect, useRef, useState } from "react";
import { BrandMark } from "@/components/brand-mark";
import { ReferenceDataAttribution } from "@/components/geo-attribution";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuLinkItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { UpdateNotice } from "@/components/update-notice";
import { displayName, logout, type User } from "@/lib/auth";
import { devicesQueryOptions } from "@/lib/devices";
import { type NavGroup, type NavItem, navItems, visibleNavGroups } from "@/lib/nav";
import { settingsQueryOptions } from "@/lib/settings";
import { ignoreShortcut } from "@/lib/shortcuts";
import { setTheme, type Theme, themeOptions, useTheme } from "@/lib/theme";

/** The user documentation site, built from docs/ in the repository. */
const docsUrl = "https://jlbyh2o.github.io/Eddymeter/";
const SIDEBAR_STORAGE_KEY = "eddymeter-sidebar-collapsed";

const navIcons: Record<string, LucideIcon> = {
  "/": LayoutDashboardIcon,
  "/explore": CompassIcon,
  "/devices": RouterIcon,
  "/subnet-labels": TagsIcon,
  "/users": UsersIcon,
  "/audit-log": ScrollTextIcon,
  "/settings": SettingsIcon,
};

function readCollapsed(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

function saveCollapsed(collapsed: boolean) {
  try {
    localStorage.setItem(SIDEBAR_STORAGE_KEY, collapsed ? "1" : "0");
  } catch {
    // Storage can be blocked in private browsing; ignore.
  }
}

function userInitials(user: User): string {
  const name = displayName(user).trim();
  const parts = name.split(/\s+/).filter(Boolean);
  if (parts.length >= 2) {
    return `${parts[0]?.[0] ?? ""}${parts[1]?.[0] ?? ""}`.toUpperCase();
  }
  return name.slice(0, 2).toUpperCase() || "U";
}

/** The layout for signed-in pages: collapsible sidebar navigation, mobile drawer, and content area. */
export function AppShell({ user, children }: { user: User; children: React.ReactNode }) {
  const navigate = useNavigate();
  const [collapsed, setCollapsed] = useState(readCollapsed);
  const [mobileOpen, setMobileOpen] = useState(false);
  const groups = visibleNavGroups(navItems, user.role);

  const settings = useQuery({
    ...settingsQueryOptions,
    retry: false,
    refetchOnWindowFocus: false,
  });
  const devices = useQuery({
    ...devicesQueryOptions,
    retry: false,
    refetchOnWindowFocus: false,
  });

  const orgName = settings.data?.settings.organization.name.trim();
  const pendingCount = (devices.data ?? []).filter((d) => d.status === "pending").length;
  const unhealthyCount = (devices.data ?? []).filter(
    (d) => d.status === "approved" && d.health && d.health.status !== "ok",
  ).length;
  const deviceAttention = pendingCount + unhealthyCount;

  const toggleCollapsed = () => {
    setCollapsed((prev) => {
      const next = !prev;
      saveCollapsed(next);
      return next;
    });
  };

  // Global quick navigation shortcuts: g then d (Dashboard), g then e (Explore), g then v (Devices).
  const chord = useRef<{ key: string; at: number } | null>(null);
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (ignoreShortcut(event)) {
        return;
      }
      const key = event.key.toLowerCase();
      const now = Date.now();
      if (chord.current && chord.current.key === "g" && now - chord.current.at < 800) {
        chord.current = null;
        if (key === "d") {
          event.preventDefault();
          void navigate({ to: "/" });
        } else if (key === "e") {
          event.preventDefault();
          void navigate({ to: "/explore" });
        } else if (key === "v") {
          event.preventDefault();
          void navigate({ to: "/devices" });
        }
        return;
      }
      if (key === "g") {
        chord.current = { key: "g", at: now };
      } else {
        chord.current = null;
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [navigate]);

  useEffect(() => {
    if (!mobileOpen) {
      return;
    }
    const onEscape = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setMobileOpen(false);
      }
    };
    window.addEventListener("keydown", onEscape);
    return () => window.removeEventListener("keydown", onEscape);
  }, [mobileOpen]);

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      {/* Desktop sidebar */}
      <aside
        className={cn(
          "sticky top-0 hidden h-screen shrink-0 flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground transition-[width] duration-200 lg:flex",
          collapsed ? "w-16" : "w-60",
        )}
      >
        <div
          className={cn(
            "flex h-14 items-center border-b border-sidebar-border",
            collapsed ? "justify-center px-2" : "justify-between gap-2 px-3.5",
          )}
        >
          <Link
            to="/"
            className={cn(
              "flex min-w-0 items-center gap-2.5 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-sidebar-ring",
              collapsed && "justify-center",
            )}
            title={orgName ? `Eddymeter · ${orgName}` : "Eddymeter"}
          >
            <BrandMark />
            {!collapsed && (
              <div className="min-w-0">
                <div className="truncate text-sm font-semibold tracking-tight leading-tight">
                  Eddymeter
                </div>
                {orgName && (
                  <div className="truncate text-xs text-muted-foreground leading-tight">
                    {orgName}
                  </div>
                )}
              </div>
            )}
          </Link>
          {!collapsed && (
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              onClick={toggleCollapsed}
              aria-label="Collapse sidebar"
              title="Collapse sidebar"
              className="text-muted-foreground hover:text-foreground"
            >
              <PanelLeftCloseIcon />
            </Button>
          )}
        </div>

        <nav
          aria-label="Main"
          className={cn("flex-1 overflow-y-auto py-3", collapsed ? "px-2" : "px-2.5")}
        >
          <NavGroupsList
            groups={groups}
            collapsed={collapsed}
            deviceAttention={deviceAttention}
            deviceAttentionTone={unhealthyCount > 0 ? "warning" : "info"}
          />
        </nav>

        <div
          className={cn(
            "space-y-2 border-t border-sidebar-border p-2.5",
            collapsed && "flex flex-col items-center px-2",
          )}
        >
          {collapsed ? (
            <>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                onClick={toggleCollapsed}
                aria-label="Expand sidebar"
                title="Expand sidebar"
                className="text-muted-foreground hover:text-foreground"
              >
                <PanelLeftOpenIcon />
              </Button>
              <ThemeQuickToggle compact />
            </>
          ) : (
            <ThemeQuickToggle />
          )}
          <UserMenu user={user} collapsed={collapsed} />
        </div>
      </aside>

      {/* Mobile navigation drawer */}
      {mobileOpen && (
        <div className="fixed inset-0 z-50 flex lg:hidden">
          <button
            type="button"
            aria-label="Close navigation menu"
            className="fixed inset-0 bg-black/40 backdrop-blur-[1px]"
            onClick={() => setMobileOpen(false)}
          />
          <div className="relative z-10 flex h-full w-64 max-w-[82vw] flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground shadow-xl">
            <div className="flex h-14 items-center justify-between border-b border-sidebar-border px-3.5">
              <Link
                to="/"
                onClick={() => setMobileOpen(false)}
                className="flex min-w-0 items-center gap-2.5"
              >
                <BrandMark />
                <div className="min-w-0">
                  <div className="truncate text-sm font-semibold tracking-tight leading-tight">
                    Eddymeter
                  </div>
                  {orgName && (
                    <div className="truncate text-xs text-muted-foreground leading-tight">
                      {orgName}
                    </div>
                  )}
                </div>
              </Link>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Close navigation"
                onClick={() => setMobileOpen(false)}
              >
                <XIcon />
              </Button>
            </div>
            <nav aria-label="Mobile" className="flex-1 overflow-y-auto px-2.5 py-3">
              <NavGroupsList
                groups={groups}
                collapsed={false}
                deviceAttention={deviceAttention}
                deviceAttentionTone={unhealthyCount > 0 ? "warning" : "info"}
                onNavigate={() => setMobileOpen(false)}
              />
            </nav>
            <div className="space-y-2 border-t border-sidebar-border p-2.5">
              <ThemeQuickToggle />
              <UserMenu user={user} collapsed={false} />
            </div>
          </div>
        </div>
      )}

      {/* Main workspace column */}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Mobile sticky top bar */}
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between gap-3 border-b bg-card/90 px-4 backdrop-blur-sm lg:hidden">
          <div className="flex min-w-0 items-center gap-2.5">
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label="Open navigation"
              aria-expanded={mobileOpen}
              onClick={() => setMobileOpen(true)}
            >
              <MenuIcon />
            </Button>
            <Link to="/" className="flex min-w-0 items-center gap-2">
              <BrandMark className="size-6.5" />
              <span className="truncate text-sm font-semibold tracking-tight">Eddymeter</span>
            </Link>
          </div>
          <div className="flex items-center gap-1.5">
            <ThemeQuickToggle compact />
          </div>
        </header>

        <main className="flex-1 px-4 py-6 sm:px-6 lg:px-8">
          <UpdateNotice user={user} />
          {children}
        </main>

        <footer className="border-t border-border/60 px-4 py-4 sm:px-6 lg:px-8">
          <ReferenceDataAttribution />
        </footer>
      </div>
    </div>
  );
}

function NavGroupsList({
  groups,
  collapsed,
  deviceAttention,
  deviceAttentionTone,
  onNavigate,
}: {
  groups: NavGroup[];
  collapsed: boolean;
  deviceAttention: number;
  deviceAttentionTone: "warning" | "info";
  onNavigate?: () => void;
}) {
  return (
    <div className="space-y-4">
      {groups.map((group, idx) => (
        <div key={group.id} className="space-y-1">
          {collapsed ? (
            idx > 0 && <div className="mx-2 my-2 h-px bg-sidebar-border" aria-hidden="true" />
          ) : (
            <div className="px-2.5 pb-1 text-[11px] font-medium tracking-wider text-muted-foreground/80 uppercase">
              {group.label}
            </div>
          )}
          <ul className="space-y-0.5">
            {group.items.map((item) => (
              <li key={item.to}>
                <SidebarNavLink
                  item={item}
                  collapsed={collapsed}
                  badge={
                    item.to === "/devices" && deviceAttention > 0 ? deviceAttention : undefined
                  }
                  badgeTone={deviceAttentionTone}
                  onNavigate={onNavigate}
                />
              </li>
            ))}
          </ul>
        </div>
      ))}
    </div>
  );
}

function SidebarNavLink({
  item,
  collapsed,
  badge,
  badgeTone,
  onNavigate,
}: {
  item: NavItem;
  collapsed: boolean;
  badge?: number;
  badgeTone: "warning" | "info";
  onNavigate?: () => void;
}) {
  const Icon = navIcons[item.to] ?? CompassIcon;
  return (
    <Link
      to={item.to}
      activeOptions={{ exact: item.to === "/" }}
      onClick={onNavigate}
      title={collapsed ? item.label : undefined}
      className={cn(
        "group relative flex items-center rounded-lg text-sm text-muted-foreground transition-colors hover:bg-sidebar-accent/70 hover:text-sidebar-accent-foreground focus-visible:ring-2 focus-visible:ring-sidebar-ring data-[status=active]:bg-sidebar-accent data-[status=active]:font-medium data-[status=active]:text-sidebar-accent-foreground data-[status=active]:[&_svg]:text-sidebar-primary",
        collapsed ? "justify-center p-2" : "gap-2.5 px-2.5 py-2",
      )}
    >
      <Icon className="size-4 shrink-0 transition-colors" aria-hidden="true" />
      {collapsed ? (
        <>
          <span className="sr-only">{item.label}</span>
          {badge !== undefined && (
            <span
              aria-hidden="true"
              className={cn(
                "absolute top-1.5 right-1.5 size-2 rounded-full",
                badgeTone === "warning" ? "bg-warning" : "bg-primary",
              )}
            />
          )}
        </>
      ) : (
        <>
          <span className="min-w-0 flex-1 truncate">{item.label}</span>
          {badge !== undefined && (
            <span
              title={`${badge} need attention`}
              className={cn(
                "inline-flex h-5 min-w-5 items-center justify-center rounded-full px-1.5 text-[11px] font-medium tabular-nums",
                badgeTone === "warning"
                  ? "bg-warning/15 text-warning"
                  : "bg-primary/15 text-primary",
              )}
            >
              {badge}
              <span className="sr-only"> need attention</span>
            </span>
          )}
        </>
      )}
    </Link>
  );
}

const themeIcons: Record<Theme, LucideIcon> = {
  light: SunIcon,
  dark: MoonIcon,
  system: MonitorIcon,
};

const themeOrder: Theme[] = ["light", "dark", "system"];

/** Quick 1-click theme switcher for the sidebar footer and mobile header. */
function ThemeQuickToggle({ compact = false }: { compact?: boolean }) {
  const theme = useTheme();
  if (compact) {
    const Icon = themeIcons[theme];
    const next = themeOrder[(themeOrder.indexOf(theme) + 1) % themeOrder.length] ?? "system";
    return (
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        onClick={() => setTheme(next)}
        aria-label={`Theme: ${theme}. Switch to ${next}`}
        title={`Theme: ${theme} (click for ${next})`}
        className="text-muted-foreground hover:text-foreground"
      >
        <Icon />
      </Button>
    );
  }
  return (
    <fieldset
      aria-label="Color theme"
      className="grid grid-cols-3 gap-0.5 rounded-lg border border-sidebar-border bg-background/60 p-0.5"
    >
      <legend className="sr-only">Color theme</legend>
      {themeOptions.map((o) => {
        const Icon = themeIcons[o.value];
        const active = theme === o.value;
        return (
          <button
            key={o.value}
            type="button"
            aria-pressed={active}
            title={o.label}
            onClick={() => setTheme(o.value)}
            className={cn(
              "inline-flex items-center justify-center gap-1 rounded-md py-1 text-xs transition-colors",
              active
                ? "bg-card font-medium text-foreground shadow-xs"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <Icon className="size-3.5" aria-hidden="true" />
            <span>{o.label}</span>
          </button>
        );
      })}
    </fieldset>
  );
}

function UserMenu({ user, collapsed }: { user: User; collapsed: boolean }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const signOut = useMutation({
    mutationFn: logout,
    onSettled: async () => {
      queryClient.clear();
      await navigate({ to: "/login" });
    },
  });

  const name = displayName(user);
  const roleLabel = user.role === "admin" ? "Admin" : "Viewer";

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="ghost"
            className={cn(
              "h-auto w-full rounded-lg transition-colors",
              collapsed ? "size-9 justify-center p-0" : "justify-start gap-2.5 px-2 py-1.5",
            )}
          />
        }
        aria-label={collapsed ? `${name} (${roleLabel})` : undefined}
      >
        <span
          aria-hidden="true"
          className="inline-flex size-7 shrink-0 items-center justify-center rounded-full bg-primary/12 text-xs font-semibold text-primary"
        >
          {userInitials(user)}
        </span>
        {!collapsed && (
          <>
            <span className="min-w-0 flex-1 text-left">
              <span className="block truncate text-sm font-medium text-foreground leading-tight">
                {name}
              </span>
              <span className="block truncate text-xs text-muted-foreground leading-tight">
                {roleLabel}
              </span>
            </span>
            <ChevronsUpDownIcon className="size-3.5 shrink-0 text-muted-foreground" />
          </>
        )}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" side="top" className="w-56">
        <DropdownMenuGroup>
          <DropdownMenuLabel>
            <div className="font-medium text-foreground">{name}</div>
            <div>
              {user.username} · {roleLabel}
            </div>
          </DropdownMenuLabel>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem onClick={() => navigate({ to: "/account" })}>
          <KeyRoundIcon />
          Account and security
        </DropdownMenuItem>
        <DropdownMenuLinkItem href={docsUrl} target="_blank" rel="noopener noreferrer">
          <BookOpenIcon />
          Documentation
        </DropdownMenuLinkItem>
        <DropdownMenuItem onClick={() => signOut.mutate()} disabled={signOut.isPending}>
          <LogOutIcon />
          Sign out
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <ThemeChoice />
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** The Light / Dark / System choice, saved in this browser. */
function ThemeChoice() {
  const theme = useTheme();
  return (
    <DropdownMenuGroup>
      <DropdownMenuLabel>Theme</DropdownMenuLabel>
      <DropdownMenuRadioGroup value={theme} onValueChange={(v) => setTheme(v as Theme)}>
        {themeOptions.map((o) => {
          const Icon = themeIcons[o.value];
          return (
            <DropdownMenuRadioItem key={o.value} value={o.value}>
              <Icon />
              {o.label}
            </DropdownMenuRadioItem>
          );
        })}
      </DropdownMenuRadioGroup>
    </DropdownMenuGroup>
  );
}
