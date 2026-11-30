import { useMutation } from "@tanstack/react-query";
import { useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { createFirstAdmin, MIN_PASSWORD_LENGTH, type User, validateNewPassword } from "@/lib/auth";

/** Creates the first admin account on a new install. */
export function SetupForm({ onCreated }: { onCreated: (user: User) => void }) {
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useMutation({
    mutationFn: () => createFirstAdmin({ username, display_name: displayName, password }),
    onSuccess: onCreated,
  });

  return (
    <form
      className="grid gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        const invalid = validateNewPassword(password, confirmation);
        setProblem(invalid);
        if (!invalid) {
          mutation.mutate();
        }
      }}
    >
      <FormError message={problem ?? errorText(mutation.error)} />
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
        id="display-name"
        label="Display name"
        autoComplete="name"
        value={displayName}
        onChange={(event) => setDisplayName(event.target.value)}
      />
      <Field
        id="password"
        label="Password"
        type="password"
        autoComplete="new-password"
        required
        hint={`At least ${MIN_PASSWORD_LENGTH} characters.`}
        value={password}
        onChange={(event) => setPassword(event.target.value)}
      />
      <Field
        id="confirm-password"
        label="Confirm password"
        type="password"
        autoComplete="new-password"
        required
        value={confirmation}
        onChange={(event) => setConfirmation(event.target.value)}
      />
      <Button type="submit" disabled={mutation.isPending}>
        {mutation.isPending ? "Creating account…" : "Create admin account"}
      </Button>
    </form>
  );
}
