import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, redirect, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "@/components/auth-layout";
import { LoginForm } from "@/components/login-form";
import { meQueryKey, meQueryOptions, safeRedirect, setupStatusQueryOptions } from "@/lib/auth";

interface LoginSearch {
  redirect?: string;
}

export const Route = createFileRoute("/login")({
  validateSearch: (search: Record<string, unknown>): LoginSearch =>
    typeof search.redirect === "string" ? { redirect: search.redirect } : {},
  beforeLoad: async ({ context, search }) => {
    if (await context.queryClient.ensureQueryData(meQueryOptions)) {
      throw redirect({ href: safeRedirect(search.redirect) });
    }
    const status = await context.queryClient.fetchQuery(setupStatusQueryOptions);
    if (status.needs_setup) {
      throw redirect({ to: "/setup" });
    }
  },
  component: LoginPage,
});

function LoginPage() {
  const search = Route.useSearch();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  return (
    <AuthLayout title="Sign in" description="Sign in to your Flowalyzer account.">
      <LoginForm
        onSignedIn={(user) => {
          queryClient.setQueryData(meQueryKey, user);
          void navigate({ href: safeRedirect(search.redirect) });
        }}
      />
    </AuthLayout>
  );
}
