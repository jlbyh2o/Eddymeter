import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import {
  createSubnetLabel,
  deleteSubnetLabel,
  formatNetworkList,
  parseNetworkList,
  type SubnetLabel,
  subnetLabelsQueryOptions,
  updateSubnetLabel,
} from "@/lib/subnet-labels";

interface DialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

function useInvalidateLabels() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: subnetLabelsQueryOptions.queryKey });
}

/**
 * A dialog that adds a subnet label, or edits one if label is given.
 * Mount it with a key per label so the form starts from that label.
 */
export function SubnetLabelDialog({
  label,
  open,
  onOpenChange,
}: DialogProps & { label?: SubnetLabel }) {
  const invalidate = useInvalidateLabels();
  const [name, setName] = useState(label?.name ?? "");
  const [description, setDescription] = useState(label?.description ?? "");
  const [internal, setInternal] = useState(label?.internal ?? true);
  const [networks, setNetworks] = useState(formatNetworkList(label?.cidrs ?? []));
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useMutation({
    mutationFn: (cidrs: string[]) => {
      const input = { name, description, internal, cidrs };
      return label ? updateSubnetLabel(label.id, input) : createSubnetLabel(input);
    },
    onSuccess: async () => {
      await invalidate();
      close(false);
    },
  });

  function close(next: boolean) {
    if (!next) {
      setName(label?.name ?? "");
      setDescription(label?.description ?? "");
      setInternal(label?.internal ?? true);
      setNetworks(formatNetworkList(label?.cidrs ?? []));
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
            const cidrs = parseNetworkList(networks);
            const invalid = cidrs.length === 0 ? "Add at least one network." : null;
            setProblem(invalid);
            if (!invalid) {
              mutation.mutate(cidrs);
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>{label ? `Edit ${label.name}` : "Add subnet label"}</DialogTitle>
            <DialogDescription>
              Reports show the label for addresses in these networks. If networks overlap, the most
              specific one wins.
            </DialogDescription>
          </DialogHeader>
          <FormError message={problem ?? errorText(mutation.error)} />
          <Field
            id="label-name"
            label="Name"
            autoComplete="off"
            required
            placeholder="Accounting"
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
          <div className="grid gap-2">
            <Label htmlFor="label-description">Description</Label>
            <Textarea
              id="label-description"
              name="label-description"
              className="min-h-10"
              placeholder="Optional"
              value={description}
              onChange={(event) => setDescription(event.target.value)}
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="label-networks">Networks</Label>
            <Textarea
              id="label-networks"
              name="label-networks"
              className="min-h-24 font-mono"
              spellCheck={false}
              autoCapitalize="none"
              placeholder={"10.0.20.0/24\n2001:db8:20::/48"}
              value={networks}
              onChange={(event) => setNetworks(event.target.value)}
            />
            <p className="text-xs text-muted-foreground">
              One per line, IPv4 or IPv6. A single address counts as a /32 or /128 network.
            </p>
          </div>
          <div className="grid gap-1.5">
            <label
              htmlFor="label-internal"
              className="flex cursor-pointer items-center gap-2 text-sm"
            >
              <Checkbox
                id="label-internal"
                checked={internal}
                onChange={(event) => setInternal(event.target.checked)}
              />
              Internal network
            </label>
            <p className="text-xs text-muted-foreground">
              For devices that derive traffic direction from addresses: hosts in an internal network
              are your own, and hosts in other labeled networks are remote, even with private
              addresses. Clear it for a label that names a remote site or service.
            </p>
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={mutation.isPending}>
              {label ? "Save" : "Add label"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** A dialog that confirms deleting a subnet label. */
export function DeleteSubnetLabelDialog({
  label,
  open,
  onOpenChange,
}: DialogProps & { label: SubnetLabel }) {
  const invalidate = useInvalidateLabels();
  const mutation = useMutation({
    mutationFn: () => deleteSubnetLabel(label.id),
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
          <DialogTitle>Delete {label.name}?</DialogTitle>
          <DialogDescription>
            Reports will stop showing this label, including for past traffic. Saved filters that use
            it will need to be fixed. This cannot be undone.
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
            Delete label
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
