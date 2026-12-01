import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useId } from "react";
import { errorText, FormError } from "@/components/form-error";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { setTwoFactorRequired, twoFactorQueryOptions } from "@/lib/two-factor";

/**
 * The admin setting that requires two-factor for every user. Admins must
 * use two-factor themselves before turning it on, so they can't lock
 * themselves out.
 */
export function TwoFactorPolicyCard({ selfEnrolled }: { selfEnrolled: boolean }) {
  const requireId = useId();
  const queryClient = useQueryClient();
  const status = useQuery(twoFactorQueryOptions);
  const mutation = useMutation({
    mutationFn: setTwoFactorRequired,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: twoFactorQueryOptions.queryKey });
    },
  });
  const required = status.data?.required ?? false;
  const blocked = !required && !selfEnrolled;

  return (
    <Card className="shadow-2xs">
      <CardHeader>
        <CardTitle>Two-factor authentication</CardTitle>
        <CardDescription>
          Users who haven't set up two-factor must do so at their next sign-in, before they can use
          anything else.
        </CardDescription>
      </CardHeader>
      <CardContent className="grid gap-3">
        <FormError message={errorText(status.error) ?? errorText(mutation.error)} />
        <label
          htmlFor={requireId}
          className="inline-flex cursor-pointer items-center gap-2 text-sm"
        >
          <Checkbox
            id={requireId}
            checked={required}
            disabled={status.isPending || mutation.isPending || blocked}
            onChange={(event) => mutation.mutate(event.target.checked)}
          />
          Require two-factor for all users
        </label>
        {blocked && (
          <p className="text-sm text-muted-foreground">
            To require it,{" "}
            <Link to="/account" className="underline underline-offset-4">
              turn on two-factor for your own account
            </Link>{" "}
            first.
          </p>
        )}
      </CardContent>
    </Card>
  );
}
