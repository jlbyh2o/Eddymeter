import { useMutation } from "@tanstack/react-query";
import { useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { login, type User } from "@/lib/auth";

/** The sign-in form. onSignedIn runs after a successful sign-in. */
export function LoginForm({ onSignedIn }: { onSignedIn: (user: User) => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const mutation = useMutation({
    mutationFn: () => login(username, password),
    onSuccess: onSignedIn,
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
