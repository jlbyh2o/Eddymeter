import { useMutation } from "@tanstack/react-query";
import { useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { isUnauthorized } from "@/lib/api";
import { login, loginTwoFactor, type Me, needsSecondFactor } from "@/lib/auth";

/**
 * The sign-in form. Accounts with two-factor authentication get a second
 * step that asks for a code. onSignedIn runs after a successful sign-in.
 */
export function LoginForm({ onSignedIn }: { onSignedIn: (user: Me) => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [step, setStep] = useState<"password" | "code">("password");
  const [expired, setExpired] = useState<string | null>(null);
  const mutation = useMutation({
    mutationFn: () => login(username, password),
    onSuccess: (result) => {
      if (needsSecondFactor(result)) {
        setStep("code");
        return;
      }
      onSignedIn(result);
    },
  });

  if (step === "code") {
    return (
      <SecondFactorForm
        onSignedIn={onSignedIn}
        onRestart={(message) => {
          setStep("password");
          setPassword("");
          setExpired(message);
          mutation.reset();
        }}
      />
    );
  }

  return (
    <form
      className="grid gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        setExpired(null);
        mutation.mutate();
      }}
    >
      <FormError message={expired ?? errorText(mutation.error)} />
      <Field
        id="username"
        label="Username"
        autoComplete="username"
        autoCapitalize="none"
        autoFocus
        required
        value={username}
        onChange={(event) => setUsername(event.target.value)}
      />
      <Field
        id="password"
        label="Password"
        type="password"
        autoComplete="current-password"
        required
        value={password}
        onChange={(event) => setPassword(event.target.value)}
      />
      <Button type="submit" disabled={mutation.isPending}>
        {mutation.isPending ? "Signing in…" : "Sign in"}
      </Button>
    </form>
  );
}

/**
 * The second sign-in step: a code from an authenticator app, or a recovery
 * code. onRestart returns to the password step, with a message when the
 * attempt expired.
 */
function SecondFactorForm({
  onSignedIn,
  onRestart,
}: {
  onSignedIn: (user: Me) => void;
  onRestart: (message: string | null) => void;
}) {
  const [useRecovery, setUseRecovery] = useState(false);
  const [code, setCode] = useState("");
  const mutation = useMutation({
    mutationFn: () =>
      loginTwoFactor(useRecovery ? { recovery_code: code } : { code: code.replace(/\s/g, "") }),
    onSuccess: onSignedIn,
    onError: (error) => {
      // The sign-in attempt expired; start over with the password.
      if (isUnauthorized(error)) {
        onRestart(error.message);
      }
    },
  });

  return (
    <form
      className="grid gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        mutation.mutate();
      }}
    >
      <FormError message={errorText(mutation.error)} />
      {useRecovery ? (
        <Field
          key="recovery"
          id="recovery-code"
          label="Recovery code"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          autoFocus
          required
          hint="Each recovery code works once."
          value={code}
          onChange={(event) => setCode(event.target.value)}
        />
      ) : (
        <Field
          key="code"
          id="code"
          label="Authentication code"
          inputMode="numeric"
          autoComplete="one-time-code"
          autoFocus
          required
          hint="Enter the 6-digit code from your authenticator app."
          value={code}
          onChange={(event) => setCode(event.target.value)}
        />
      )}
      <Button type="submit" disabled={mutation.isPending}>
        {mutation.isPending ? "Verifying…" : "Verify"}
      </Button>
      <div className="flex justify-between gap-2 text-sm">
        <Button
          type="button"
          variant="link"
          className="h-auto p-0"
          onClick={() => {
            setUseRecovery(!useRecovery);
            setCode("");
            mutation.reset();
          }}
        >
          {useRecovery ? "Use an authentication code" : "Use a recovery code"}
        </Button>
        <Button
          type="button"
          variant="link"
          className="h-auto p-0 text-muted-foreground"
          onClick={() => onRestart(null)}
        >
          Back
        </Button>
      </div>
    </form>
  );
}
