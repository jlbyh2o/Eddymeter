import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { EllipsisIcon, PlusIcon } from "lucide-react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { DeleteSubnetLabelDialog, SubnetLabelDialog } from "@/components/subnet-label-dialogs";
import { SubnetLookup } from "@/components/subnet-lookup";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  filterSubnetLabels,
  type SubnetLabel,
  subnetLabelsQueryOptions,
} from "@/lib/subnet-labels";

export const Route = createFileRoute("/_app/subnet-labels")({
  loader: ({ context }) => context.queryClient.ensureQueryData(subnetLabelsQueryOptions),
  component: SubnetLabelsPage,
});

type Pending = { kind: "add" } | { kind: "edit" | "delete"; label: SubnetLabel } | null;

function SubnetLabelsPage() {
  const { user } = Route.useRouteContext();
  const canEdit = user.role === "admin";
  const labels = useQuery(subnetLabelsQueryOptions);
  const [query, setQuery] = useState("");
  const [pending, setPending] = useState<Pending>(null);
  const all = labels.data ?? [];
  const shown = filterSubnetLabels(all, query);
  const closeDialog = (open: boolean) => !open && setPending(null);

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Subnet labels</h1>
          <p className="text-muted-foreground">
            Friendly names for your networks, such as “Accounting” for 10.0.20.0/24. Labels apply to
            past traffic too.
          </p>
        </div>
        {canEdit && (
          <Button onClick={() => setPending({ kind: "add" })}>
            <PlusIcon data-icon="inline-start" />
            Add label
          </Button>
        )}
      </div>

      <SubnetLookup />

      <FormError message={errorText(labels.error)} />

      {all.length > 0 && (
        <Input
          aria-label="Filter labels"
          className="max-w-xs"
          placeholder="Filter by name or network"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
      )}

      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Name</TableHead>
            <TableHead>Networks</TableHead>
            {canEdit && (
              <TableHead className="w-12">
                <span className="sr-only">Actions</span>
              </TableHead>
            )}
          </TableRow>
        </TableHeader>
        <TableBody>
          {labels.isSuccess && shown.length === 0 && (
            <TableRow>
              <TableCell colSpan={canEdit ? 3 : 2} className="text-center text-muted-foreground">
                {all.length === 0
                  ? canEdit
                    ? "No subnet labels yet. Add one to name a network."
                    : "No subnet labels yet. An admin can add them."
                  : "No labels match the filter."}
              </TableCell>
            </TableRow>
          )}
          {shown.map((label) => (
            <TableRow key={label.id}>
              <TableCell className="align-top whitespace-normal">
                <div className="font-medium">{label.name}</div>
                {label.description && (
                  <div className="whitespace-pre-line text-muted-foreground">
                    {label.description}
                  </div>
                )}
              </TableCell>
              <TableCell className="align-top whitespace-normal">
                <div className="flex flex-wrap gap-1">
                  {label.cidrs.map((cidr) => (
                    <Badge key={cidr} variant="secondary" className="font-mono">
                      {cidr}
                    </Badge>
                  ))}
                </div>
              </TableCell>
              {canEdit && (
                <TableCell className="align-top">
                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={<Button variant="ghost" size="icon-sm" />}
                      aria-label={`Actions for ${label.name}`}
                    >
                      <EllipsisIcon />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="w-40">
                      <DropdownMenuItem onClick={() => setPending({ kind: "edit", label })}>
                        Edit…
                      </DropdownMenuItem>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        variant="destructive"
                        onClick={() => setPending({ kind: "delete", label })}
                      >
                        Delete…
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </TableCell>
              )}
            </TableRow>
          ))}
        </TableBody>
      </Table>

      {pending?.kind === "add" && <SubnetLabelDialog open onOpenChange={closeDialog} />}
      {pending?.kind === "edit" && (
        <SubnetLabelDialog
          key={pending.label.id}
          label={pending.label}
          open
          onOpenChange={closeDialog}
        />
      )}
      {pending?.kind === "delete" && (
        <DeleteSubnetLabelDialog label={pending.label} open onOpenChange={closeDialog} />
      )}
    </div>
  );
}
