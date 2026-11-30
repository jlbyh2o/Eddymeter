import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
import { RoleSelect } from "@/components/role-select";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  displayName,
  MIN_PASSWORD_LENGTH,
  meQueryKey,
  type Role,
  type User,
  validateNewPassword,
} from "@/lib/auth";
import { resetTwoFactor, twoFactorQueryOptions } from "@/lib/two-factor";
import { createUser, deleteUser, resetPassword, usersQueryOptions } from "@/lib/users";

interface DialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

function useInvalidateUsers() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: usersQueryOptions.queryKey });
}

/** A dialog that adds a user. */
export function AddUserDialog({ open, onOpenChange }: DialogProps) {
  const invalidate = useInvalidateUsers();
  const [username, setUsername] = useState("");
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [role, setRole] = useState<Role>("viewer");
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useMutation({
    mutationFn: () => createUser({ username, display_name: name, password, role }),
    onSuccess: async () => {
      await invalidate();
      close(false);
    },
  });

  function close(next: boolean) {
    if (!next) {
      setUsername("");
      setName("");
      setPassword("");
      setConfirmation("");
      setRole("viewer");
      setProblem(null);
      mutation.reset();
    }
    onOpenChange(next);
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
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
          <DialogHeader>
            <DialogTitle>Add user</DialogTitle>
            <DialogDescription>
              Share the password with the user over a safe channel.
            </DialogDescription>
          </DialogHeader>
          <FormError message={problem ?? errorText(mutation.error)} />
          <Field
            id="new-username"
            label="Username"
            autoComplete="off"
            autoCapitalize="none"
            required
            value={username}
            onChange={(event) => setUsername(event.target.value)}
          />
          <Field
            id="new-display-name"
            label="Display name"
            autoComplete="off"
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
          <RoleSelect id="new-role" value={role} onChange={setRole} />
          <Field
            id="new-password"
            label="Password"
            type="password"
            autoComplete="new-password"
            required
            hint={`At least ${MIN_PASSWORD_LENGTH} characters.`}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
          <Field
            id="new-confirm-password"
            label="Confirm password"
            type="password"
            autoComplete="new-password"
            required
            value={confirmation}
            onChange={(event) => setConfirmation(event.target.value)}
          />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={mutation.isPending}>
              Add user
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** A dialog that sets a new password for another user. */
export function ResetPasswordDialog({ user, open, onOpenChange }: DialogProps & { user: User }) {
  const [password, setPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useMutation({
    mutationFn: () => resetPassword(user.id, password),
    onSuccess: () => close(false),
  });

  function close(next: boolean) {
    if (!next) {
      setPassword("");
      setConfirmation("");
      setProblem(null);
      mutation.reset();
    }
    onOpenChange(next);
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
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
          <DialogHeader>
            <DialogTitle>Reset password for {displayName(user)}</DialogTitle>
            <DialogDescription>
              This also signs {displayName(user)} out everywhere.
            </DialogDescription>
          </DialogHeader>
          <FormError message={problem ?? errorText(mutation.error)} />
          <Field
            id="reset-password"
            label="New password"
            type="password"
            autoComplete="new-password"
            required
            hint={`At least ${MIN_PASSWORD_LENGTH} characters.`}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
          <Field
            id="reset-confirm-password"
            label="Confirm new password"
            type="password"
            autoComplete="new-password"
            required
            value={confirmation}
            onChange={(event) => setConfirmation(event.target.value)}
          />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={mutation.isPending}>
              Reset password
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** A dialog that confirms deleting a user. */
export function DeleteUserDialog({ user, open, onOpenChange }: DialogProps & { user: User }) {
  const invalidate = useInvalidateUsers();
  const mutation = useMutation({
    mutationFn: () => deleteUser(user.id),
    onSuccess: async () => {
      await invalidate();
      onOpenChange(false);
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          mutation.reset();
        }
        onOpenChange(next);
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Delete {displayName(user)}?</DialogTitle>
          <DialogDescription>
            The account {user.username} will be removed and signed out. This cannot be undone.
          </DialogDescription>
        </DialogHeader>
        <FormError message={errorText(mutation.error)} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={mutation.isPending}
            onClick={() => mutation.mutate()}
          >
            Delete user
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** A dialog that confirms turning off two-factor for another user. */
export function ResetTwoFactorDialog({ user, open, onOpenChange }: DialogProps & { user: User }) {
  const queryClient = useQueryClient();
  const invalidate = useInvalidateUsers();
  const mutation = useMutation({
    mutationFn: () => resetTwoFactor(user.id),
    onSuccess: async () => {
      await invalidate();
      // Admins may reset their own two-factor.
      await queryClient.invalidateQueries({ queryKey: meQueryKey, refetchType: "all" });
      await queryClient.invalidateQueries({ queryKey: twoFactorQueryOptions.queryKey });
      onOpenChange(false);
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          mutation.reset();
        }
        onOpenChange(next);
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Reset two-factor for {displayName(user)}?</DialogTitle>
          <DialogDescription>
            Their authenticator app and recovery codes stop working, and they sign in with only
            their password until they set up two-factor again. If two-factor is required for all
            users, they must set it up at their next sign-in.
          </DialogDescription>
        </DialogHeader>
        <FormError message={errorText(mutation.error)} />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={mutation.isPending}
            onClick={() => mutation.mutate()}
          >
            Reset two-factor
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
