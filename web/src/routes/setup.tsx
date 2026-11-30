import { useQueryClient } from "@tanstack/react-query";
import { createFileRoute, redirect, useNavigate } from "@tanstack/react-router";
import { AuthLayout } from "@/components/auth-layout";
import { SetupForm } from "@/components/setup-form";
import { meQueryKey, setupStatusQueryOptions } from "@/lib/auth";

// Shown only on a new install, until the first admin account exists.
export const Route = createFileRoute("/setup")({
  beforeLoad: async ({ context }) => {
    const status = await context.queryClient.fetchQuery(setupStatusQueryOptions);
    if (!status.needs_setup) {
      throw redirect({ to: "/login" });
    }
  },
  component: SetupPage,
});

function SetupPage() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  return (
    <AuthLayout
      title="Welcome to Flowalyzer"
      description="Create the first admin account. You can add more users later."
    >
      <SetupForm
        onCreated={(user) => {
          queryClient.setQueryData(meQueryKey, user);
          queryClient.setQueryData(setupStatusQueryOptions.queryKey, { needs_setup: false });
          void navigate({ to: "/" });
        }}
      />
    </AuthLayout>
  );
}
