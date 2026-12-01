import type { QueryClient } from "@tanstack/react-query";
import { createFileRoute, Outlet, redirect } from "@tanstack/react-router";
import { AppShell } from "@/components/app-shell";
import { SetupBanner } from "@/components/setup/setup-banner";
import { StorageBanner } from "@/components/storage-banner";
import { TLSCertificateBanner } from "@/components/tls-certificate-banner";
import { meQueryOptions, setupStatusQueryOptions } from "@/lib/auth";
import { settingsQueryOptions } from "@/lib/settings";
import { setupProgressQueryOptions } from "@/lib/setup-wizard";

// The layout for every page that needs a signed-in user. Visitors without a
// session are sent to the login page, or to setup on a new install. Users
// who must set up two-factor are sent to do that first. Admins are sent to
// the setup wizard until they finish it.
export const Route = createFileRoute("/_app")({
  beforeLoad: async ({ context, location }) => {
    const user = await context.queryClient.ensureQueryData(meQueryOptions);
    if (user) {
      // An admin requires two-factor, and this user hasn't set it up yet.
      if (user.two_factor_enrollment_required) {
        throw redirect({ to: "/two-factor-setup" });
      }
      if (user.role === "admin" && !(await setupCompleted(context.queryClient))) {
        throw redirect({ to: "/setup" });
      }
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

/**
 * Reports whether the setup wizard is finished. If its state can't be
 * loaded, the app is shown anyway rather than locking admins out of every
 * page.
 */
async function setupCompleted(queryClient: QueryClient): Promise<boolean> {
  try {
    return (await queryClient.ensureQueryData(setupProgressQueryOptions)).completed;
  } catch {
    return true;
  }
}

function AppLayout() {
  const { user } = Route.useRouteContext();
  return (
    <AppShell user={user}>
      {user.role === "admin" && (
        <>
          <SetupBanner />
          <TLSCertificateBanner />
          <StorageBanner />
        </>
      )}
      <Outlet />
    </AppShell>
  );
}
