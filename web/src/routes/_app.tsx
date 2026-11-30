import { createFileRoute, Outlet, redirect } from "@tanstack/react-router";
import { AppShell } from "@/components/app-shell";
import { meQueryOptions, setupStatusQueryOptions } from "@/lib/auth";
import { settingsQueryOptions } from "@/lib/settings";

// The layout for every page that needs a signed-in user. Visitors without a
// session are sent to the login page, or to setup on a new install.
export const Route = createFileRoute("/_app")({
  beforeLoad: async ({ context, location }) => {
    const user = await context.queryClient.ensureQueryData(meQueryOptions);
    if (user) {
      // Pages show times in the organization's time zone (see useTimeZone).
      // Load it in the background; until then, the browser's zone is used.
      void context.queryClient.prefetchQuery(settingsQueryOptions);
      return { user };
    }
    const status = await context.queryClient.fetchQuery(setupStatusQueryOptions);
    if (status.needs_setup) {
      throw redirect({ to: "/setup" });
    }
    throw redirect({ to: "/login", search: { redirect: location.href } });
  },
  component: AppLayout,
});

function AppLayout() {
  const { user } = Route.useRouteContext();
  return (
    <AppShell user={user}>
      <Outlet />
    </AppShell>
  );
}
