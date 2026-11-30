import { createFileRoute, redirect, useNavigate, useRouter } from "@tanstack/react-router";
import { SetupWizard } from "@/components/setup/setup-wizard";
import { meQueryOptions, setupStatusQueryOptions } from "@/lib/auth";
import { isStepId, resumeStep, type StepId, setupProgressQueryOptions } from "@/lib/setup-wizard";

interface SetupSearch {
  step?: StepId;
}

/**
 * The first-run setup wizard. On a new install anyone can open it, to create
 * the first admin; after that it is for admins, until setup is finished or
 * when they come back to finish a skipped step.
 */
export const Route = createFileRoute("/setup")({
  validateSearch: (search: Record<string, unknown>): SetupSearch =>
    isStepId(search.step) ? { step: search.step } : {},
  beforeLoad: async ({ context, search }) => {
    const { queryClient } = context;
    // Once an account exists, setup is never needed again, so only a
    // cached "needed" is checked again.
    const cached = queryClient.getQueryData(setupStatusQueryOptions.queryKey);
    const status =
      cached && !cached.needs_setup
        ? cached
        : await queryClient.fetchQuery(setupStatusQueryOptions);
    if (status.needs_setup) {
      return { user: null, progress: null };
    }
    const user = await queryClient.ensureQueryData(meQueryOptions);
    if (!user) {
      throw redirect({ to: "/login" });
    }
    if (user.two_factor_enrollment_required) {
      throw redirect({ to: "/two-factor-setup" });
    }
    if (user.role !== "admin") {
      throw redirect({ to: "/" });
    }
    const progress = await queryClient.ensureQueryData(setupProgressQueryOptions);
    if (progress.completed && !search.step) {
      throw redirect({ to: "/" });
    }
    return { user, progress };
  },
  component: SetupPage,
});

function SetupPage() {
  const { user, progress } = Route.useRouteContext();
  const search = Route.useSearch();
  const navigate = useNavigate();
  const router = useRouter();
  const step = resumeStep({ signedIn: user !== null, progress, requested: search.step });

  return (
    <SetupWizard
      step={step}
      user={user}
      progress={progress}
      onStepChange={(next) => void navigate({ to: "/setup", search: { step: next } })}
      onFinished={() => {
        // The Explore page is where flows are analyzed; until it exists,
        // the home page is shown.
        const target = "/explore" in router.routesByPath ? "/explore" : "/";
        void router.navigate({ to: target as "/" });
      }}
    />
  );
}
