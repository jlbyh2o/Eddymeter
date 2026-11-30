import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useCallback } from "react";
import { Dashboard } from "@/components/dashboard/dashboard";
import {
  type DashboardView,
  dashboardSearch,
  dashboardView,
  validateDashboardSearch,
} from "@/lib/dashboard";

// The home dashboard is the landing page after signing in.
export const Route = createFileRoute("/_app/")({
  validateSearch: validateDashboardSearch,
  component: DashboardPage,
});

function DashboardPage() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const onViewChange = useCallback(
    (patch: Partial<DashboardView>) => {
      void navigate({
        search: (prev) =>
          dashboardSearch({
            ...dashboardView(validateDashboardSearch(prev as Record<string, unknown>)),
            ...patch,
          }),
      });
    },
    [navigate],
  );
  return <Dashboard view={dashboardView(search)} onViewChange={onViewChange} />;
}
