import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  BookOpenIcon,
  ChevronDownIcon,
  KeyRoundIcon,
  LogOutIcon,
  MonitorIcon,
  MoonIcon,
  SunIcon,
} from "lucide-react";
import type * as React from "react";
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
import { navItems, visibleNavItems } from "@/lib/nav";
import { setTheme, type Theme, themeOptions, useTheme } from "@/lib/theme";

/** The user documentation site, built from docs/ in the repository. */
const docsUrl = "https://jlbyh2o.github.io/Flowalyzer/";

/** The layout for signed-in pages: a header with navigation and a user menu. */
export function AppShell({ user, children }: { user: User; children: React.ReactNode }) {
  return (
    <div className="min-h-screen bg-background text-foreground">
      <header className="border-b">
        <div className="flex h-14 items-center gap-3 px-4 sm:gap-6 sm:px-6">
          <Link to="/" className="shrink-0 font-semibold tracking-tight">
            Flowalyzer
          </Link>
          <nav
            aria-label="Main"
            className="-m-1 flex min-w-0 flex-1 items-center gap-1 overflow-x-auto p-1"
          >
            {visibleNavItems(navItems, user.role).map((item) => (
              <Link
                key={item.to}
                to={item.to}
                activeOptions={{ exact: item.to === "/" }}
                className="shrink-0 rounded-md px-3 py-1.5 text-sm whitespace-nowrap text-muted-foreground transition-colors hover:bg-muted hover:text-foreground data-[status=active]:bg-muted data-[status=active]:font-medium data-[status=active]:text-foreground"
              >
                {item.label}
              </Link>
            ))}
          </nav>
          <UserMenu user={user} />
        </div>
      </header>
      <main className="px-4 py-8 sm:px-6">
        <UpdateNotice user={user} />
        {children}
      </main>
      <footer className="px-4 pb-6 sm:px-6">
        <ReferenceDataAttribution />
      </footer>
    </div>
  );
}

function UserMenu({ user }: { user: User }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const signOut = useMutation({
    mutationFn: logout,
    onSettled: async () => {
      queryClient.clear();
      await navigate({ to: "/login" });
    },
  });

  return (
    <DropdownMenu>
      <DropdownMenuTrigger render={<Button variant="ghost" />}>
        {displayName(user)}
        <ChevronDownIcon data-icon="inline-end" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuGroup>
          <DropdownMenuLabel>
            <div className="font-medium text-foreground">{displayName(user)}</div>
            <div>
              {user.username} · {user.role === "admin" ? "Admin" : "Viewer"}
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

const themeIcons: Record<Theme, React.ComponentType> = {
  light: SunIcon,
  dark: MoonIcon,
  system: MonitorIcon,
};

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
