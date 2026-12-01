import { useMutation } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
import { PageContainer, PageHeader } from "@/components/page-layout";
import { TwoFactorCard } from "@/components/two-factor/two-factor-card";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { changePassword, MIN_PASSWORD_LENGTH, validateNewPassword } from "@/lib/auth";

export const Route = createFileRoute("/_app/account")({
  component: AccountPage,
});

function AccountPage() {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useMutation({
    mutationFn: () => changePassword(current, next),
    onSuccess: () => {
      setCurrent("");
      setNext("");
      setConfirmation("");
    },
  });

  return (
    <PageContainer width="narrow">
      <PageHeader
        title="Account and security"
        description="Manage your password and two-factor authentication."
      />
      <div className="grid items-start gap-6 md:grid-cols-2">
        <Card className="shadow-2xs">
          <CardHeader>
            <CardTitle>Change password</CardTitle>
            <CardDescription>Changing your password signs you out everywhere else.</CardDescription>
          </CardHeader>
          <CardContent>
            <form
              className="grid gap-4"
              onSubmit={(event) => {
                event.preventDefault();
                const invalid = validateNewPassword(next, confirmation);
                setProblem(invalid);
                if (!invalid) {
                  mutation.mutate();
                }
              }}
            >
              <FormError message={problem ?? errorText(mutation.error)} />
              {mutation.isSuccess && (
                <p role="status" className="text-sm text-success">
                  Your password was changed.
                </p>
              )}
              <Field
                id="current-password"
                label="Current password"
                type="password"
                autoComplete="current-password"
                required
                value={current}
                onChange={(event) => setCurrent(event.target.value)}
              />
              <Field
                id="new-password"
                label="New password"
                type="password"
                autoComplete="new-password"
                required
                hint={`At least ${MIN_PASSWORD_LENGTH} characters.`}
                value={next}
                onChange={(event) => setNext(event.target.value)}
              />
              <Field
                id="confirm-password"
                label="Confirm new password"
                type="password"
                autoComplete="new-password"
                required
                value={confirmation}
                onChange={(event) => setConfirmation(event.target.value)}
              />
              <Button type="submit" className="justify-self-start" disabled={mutation.isPending}>
                {mutation.isPending ? "Saving…" : "Change password"}
              </Button>
            </form>
          </CardContent>
        </Card>
        <TwoFactorCard />
      </div>
    </PageContainer>
  );
}
