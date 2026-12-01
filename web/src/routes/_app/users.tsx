import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, redirect, useRouter } from "@tanstack/react-router";
import { EllipsisIcon, PlusIcon } from "lucide-react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { PageContainer, PageHeader, TableCard } from "@/components/page-layout";
import { roleLabels } from "@/components/role-select";
import { TwoFactorPolicyCard } from "@/components/two-factor/policy-card";
import { Badge } from "@/components/ui/badge";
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

type Pending = { kind: "reset" | "reset-two-factor" | "delete" | "demote-self"; user: User } | null;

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
      setPending(null);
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
    <PageContainer>
      <PageHeader
        title="Users"
        description="People who can sign in to Eddymeter."
        actions={
          <Button onClick={() => setAdding(true)}>
            <PlusIcon data-icon="inline-start" />
            Add user
          </Button>
        }
      />

      <FormError message={errorText(users.error) ?? errorText(roleChange.error)} />

      <TableCard className="shadow-2xs">
        <Table>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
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
                <TableCell className="font-mono text-[13px]">{user.username}</TableCell>
                <TableCell>
                  <Badge variant={user.role === "admin" ? "info" : "secondary"}>
                    {roleLabels[user.role]}
                  </Badge>
                </TableCell>
                <TableCell>
                  {user.two_factor_enabled ? (
                    <Badge variant="success">On</Badge>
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
                          if (user.id === me.id) {
                            setPending({ kind: "demote-self", user });
                          } else {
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
      </TableCard>

      <TwoFactorPolicyCard selfEnrolled={me.two_factor_enabled} />

      <AddUserDialog open={adding} onOpenChange={setAdding} />
      {pending?.kind === "demote-self" && (
        <Dialog open onOpenChange={(open) => !open && setPending(null)}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Make yourself a viewer?</DialogTitle>
              <DialogDescription>
                You will immediately lose admin access and won't be able to manage users, devices,
                or settings unless another admin promotes you back.
              </DialogDescription>
            </DialogHeader>
            <FormError message={errorText(roleChange.error)} />
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setPending(null)}>
                Cancel
              </Button>
              <Button
                type="button"
                variant="destructive"
                disabled={roleChange.isPending}
                onClick={() => roleChange.mutate(pending.user)}
              >
                Make viewer
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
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
    </PageContainer>
  );
}
