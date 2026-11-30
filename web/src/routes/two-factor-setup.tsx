import { useMutation, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, redirect, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { AuthLayout } from "@/components/auth-layout";
import { TwoFactorEnrollment } from "@/components/two-factor/enrollment";
import { RecoveryCodes } from "@/components/two-factor/recovery-codes";
import { Button } from "@/components/ui/button";
import { logout, type Me, markEnrolled, meQueryKey, meQueryOptions } from "@/lib/auth";

/**
 * Required two-factor setup. When an admin requires two-factor for
 * everyone, users without it are sent here after signing in and can't use
 * anything else until they finish.
 */
export const Route = createFileRoute("/two-factor-setup")({
  beforeLoad: async ({ context }) => {
    const user = await context.queryClient.ensureQueryData(meQueryOptions);
    if (!user) {
      throw redirect({ to: "/login" });
    }
    if (!user.two_factor_enrollment_required) {
      throw redirect({ to: "/" });
    }
    return { user };
  },
  component: TwoFactorSetupPage,
});

function TwoFactorSetupPage() {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [codes, setCodes] = useState<string[] | null>(null);
  const signOut = useMutation({
    mutationFn: logout,
    onSettled: async () => {
      queryClient.clear();
      await navigate({ to: "/login" });
    },
  });

  if (codes) {
    return (
      <AuthLayout title="Two-factor is on" description="You'll enter a code each time you sign in.">
        <div className="grid gap-4">
          <RecoveryCodes codes={codes} />
          <Button
            onClick={() => {
              queryClient.setQueryData<Me | null>(meQueryKey, (me) => me && markEnrolled(me));
              void navigate({ to: "/" });
            }}
          >
            Continue
          </Button>
        </div>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout
      title="Set up two-factor authentication"
      description="Your administrator requires a code from an authenticator app at each sign-in."
    >
      <div className="grid gap-4">
        <TwoFactorEnrollment onEnabled={setCodes} />
        <Button
          variant="link"
          className="h-auto justify-self-start p-0 text-muted-foreground"
          disabled={signOut.isPending}
          onClick={() => signOut.mutate()}
        >
          Sign out
        </Button>
      </div>
    </AuthLayout>
  );
}
