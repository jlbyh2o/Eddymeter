import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, redirect, useRouter } from "@tanstack/react-router";
import { EllipsisIcon, PlusIcon } from "lucide-react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { roleLabels } from "@/components/role-select";
import { TwoFactorPolicyCard } from "@/components/two-factor/policy-card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  AddUserDialog,
  DeleteUserDialog,
  ResetPasswordDialog,
  ResetTwoFactorDialog,
} from "@/components/user-dialogs";
import { displayName, meQueryKey, type User } from "@/lib/auth";
import { updateUser, usersQueryOptions } from "@/lib/users";

export const Route = createFileRoute("/_app/users")({
  beforeLoad: ({ context }) => {
    if (context.user.role !== "admin") {
      throw redirect({ to: "/" });
    }
  },
  loader: ({ context }) => context.queryClient.ensureQueryData(usersQueryOptions),
  component: UsersPage,
});

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

function formatDate(value: string | null): string {
  return value ? dateFormat.format(new Date(value)) : "Never";
}

type Pending = { kind: "reset" | "reset-two-factor" | "delete"; user: User } | null;

function UsersPage() {
  const { user: me } = Route.useRouteContext();
  const users = useQuery(usersQueryOptions);
  const queryClient = useQueryClient();
  const router = useRouter();
  const [adding, setAdding] = useState(false);
  const [pending, setPending] = useState<Pending>(null);
  const roleChange = useMutation({
    mutationFn: (user: User) =>
      updateUser(user.id, { role: user.role === "admin" ? "viewer" : "admin" }),
    onSuccess: async (updated) => {
      if (updated.id === me.id) {
        // Admins who make themselves viewers lose access to this page.
        queryClient.setQueryData(meQueryKey, updated);
        await router.invalidate();
        return;
      }
      await queryClient.invalidateQueries({ queryKey: usersQueryOptions.queryKey });
    },
  });

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Users</h1>
          <p className="text-muted-foreground">People who can sign in to Flowalyzer.</p>
        </div>
        <Button onClick={() => setAdding(true)}>
          <PlusIcon data-icon="inline-start" />
          Add user
        </Button>
      </div>

      <FormError message={errorText(users.error) ?? errorText(roleChange.error)} />

      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Username</TableHead>
            <TableHead>Role</TableHead>
            <TableHead>Two-factor</TableHead>
            <TableHead>Last sign-in</TableHead>
            <TableHead className="w-12">
              <span className="sr-only">Actions</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {users.data?.map((user) => (
            <TableRow key={user.id}>
              <TableCell className="font-medium">
                {displayName(user)}
                {user.id === me.id && <span className="text-muted-foreground"> (you)</span>}
              </TableCell>
              <TableCell>{user.username}</TableCell>
              <TableCell>
                <Badge variant={user.role === "admin" ? "default" : "secondary"}>
                  {roleLabels[user.role]}
                </Badge>
              </TableCell>
              <TableCell>
                {user.two_factor_enabled ? (
                  <Badge variant="outline">On</Badge>
                ) : (
                  <span className="text-muted-foreground">Off</span>
                )}
              </TableCell>
              <TableCell className="text-muted-foreground">
                {formatDate(user.last_login_at)}
              </TableCell>
              <TableCell>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={<Button variant="ghost" size="icon-sm" />}
                    aria-label={`Actions for ${user.username}`}
                  >
                    <EllipsisIcon />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="w-48">
                    <DropdownMenuItem
                      onClick={() => {
                        if (
                          user.id !== me.id ||
                          window.confirm("Make yourself a viewer? You will lose admin access.")
                        ) {
                          roleChange.mutate(user);
                        }
                      }}
                    >
                      {user.role === "admin" ? "Make viewer" : "Make admin"}
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => setPending({ kind: "reset", user })}>
                      Reset password…
                    </DropdownMenuItem>
                    {user.two_factor_enabled && user.id !== me.id && (
                      <DropdownMenuItem
                        onClick={() => setPending({ kind: "reset-two-factor", user })}
                      >
                        Reset two-factor…
                      </DropdownMenuItem>
                    )}
                    {user.id !== me.id && (
                      <>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          variant="destructive"
                          onClick={() => setPending({ kind: "delete", user })}
                        >
                          Delete…
                        </DropdownMenuItem>
                      </>
                    )}
                  </DropdownMenuContent>
                </DropdownMenu>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>

      <TwoFactorPolicyCard selfEnrolled={me.two_factor_enabled} />

      <AddUserDialog open={adding} onOpenChange={setAdding} />
      {pending?.kind === "reset" && (
        <ResetPasswordDialog
          user={pending.user}
          open
          onOpenChange={(open) => !open && setPending(null)}
        />
      )}
      {pending?.kind === "reset-two-factor" && (
        <ResetTwoFactorDialog
          user={pending.user}
          open
          onOpenChange={(open) => !open && setPending(null)}
        />
      )}
      {pending?.kind === "delete" && (
        <DeleteUserDialog
          user={pending.user}
          open
          onOpenChange={(open) => !open && setPending(null)}
        />
      )}
    </div>
  );
}
