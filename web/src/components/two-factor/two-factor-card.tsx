import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { type Me, markEnrolled, meQueryKey } from "@/lib/auth";
import { disableTwoFactor, regenerateRecoveryCodes, twoFactorQueryOptions } from "@/lib/two-factor";
import { TwoFactorEnrollment } from "./enrollment";
import { PasswordDialog } from "./password-dialog";
import { RecoveryCodes } from "./recovery-codes";

type Pending = "disable" | "regenerate" | null;

/** The account page's two-factor section: turn it on or off, and manage recovery codes. */
export function TwoFactorCard() {
  const queryClient = useQueryClient();
  const status = useQuery(twoFactorQueryOptions);
  const [enrolling, setEnrolling] = useState(false);
  const [codes, setCodes] = useState<string[] | null>(null);
  const [pending, setPending] = useState<Pending>(null);

  async function refresh() {
    await queryClient.invalidateQueries({ queryKey: twoFactorQueryOptions.queryKey });
  }

  let body: ReactNode;
  if (status.isPending) {
    body = <p className="text-sm text-muted-foreground">Loading…</p>;
  } else if (status.isError) {
    body = <FormError message={errorText(status.error)} />;
  } else if (codes) {
    body = (
      <div className="grid gap-4">
        <RecoveryCodes codes={codes} />
        <Button className="justify-self-start" onClick={() => setCodes(null)}>
          Done
        </Button>
      </div>
    );
  } else if (enrolling) {
    body = (
      <TwoFactorEnrollment
        onCancel={() => setEnrolling(false)}
        onEnabled={async (recoveryCodes) => {
          setEnrolling(false);
          setCodes(recoveryCodes);
          queryClient.setQueryData<Me | null>(meQueryKey, (me) => me && markEnrolled(me));
          await refresh();
        }}
      />
    );
  } else if (!status.data.enabled) {
    body = (
      <div className="grid gap-3">
        <p className="text-sm">Two-factor authentication is off.</p>
        <Button className="justify-self-start" onClick={() => setEnrolling(true)}>
          Turn on two-factor
        </Button>
      </div>
    );
  } else {
    const left = status.data.recovery_codes_left;
    body = (
      <div className="grid gap-3">
        <p className="text-sm">
          Two-factor authentication is on. You have {left} unused recovery{" "}
          {left === 1 ? "code" : "codes"}.
        </p>
        {status.data.required && (
          <p className="text-sm text-muted-foreground">
            Your administrator requires two-factor for all users, so it can't be turned off.
          </p>
        )}
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" onClick={() => setPending("regenerate")}>
            New recovery codes…
          </Button>
          {!status.data.required && (
            <Button variant="outline" onClick={() => setPending("disable")}>
              Turn off…
            </Button>
          )}
        </div>
      </div>
    );
  }

  return (
    <Card className="shadow-2xs">
      <CardHeader>
        <CardTitle>Two-factor authentication</CardTitle>
        <CardDescription>
          After your password, sign in with a code from an authenticator app on your phone.
        </CardDescription>
      </CardHeader>
      <CardContent>
        {body}
        <PasswordDialog
          open={pending === "regenerate"}
          onOpenChange={(open) => !open && setPending(null)}
          title="New recovery codes"
          description="Your current recovery codes stop working."
          confirmLabel="Create new codes"
          onConfirm={regenerateRecoveryCodes}
          onDone={async (fresh) => {
            setCodes(fresh);
            await refresh();
          }}
        />
        <PasswordDialog
          open={pending === "disable"}
          onOpenChange={(open) => !open && setPending(null)}
          title="Turn off two-factor"
          description="You'll sign in with your password only, and your recovery codes stop working."
          confirmLabel="Turn off"
          destructive
          onConfirm={disableTwoFactor}
          onDone={async () => {
            queryClient.setQueryData<Me | null>(
              meQueryKey,
              (me) => me && { ...me, two_factor_enabled: false },
            );
            await refresh();
          }}
        />
      </CardContent>
    </Card>
  );
}
