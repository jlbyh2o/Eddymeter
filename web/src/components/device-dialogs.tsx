import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Field } from "@/components/field";
import { errorText, FormError } from "@/components/form-error";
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
  approveDevice,
  type Device,
  deleteDevice,
  deviceLabel,
  devicesQueryKey,
  MAX_DEVICE_NAME_LENGTH,
  renameDevice,
  validateDeviceName,
} from "@/lib/devices";

interface DeviceDialogProps {
  device: Device;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Called after the change is saved, with the updated device. */
  onDone?: (device: Device) => void;
}

function useInvalidateDevices() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: devicesQueryKey });
}

/**
 * A dialog that names a device. In "approve" mode it also approves it, so its
 * flows are stored from then on; in "rename" mode it only renames it.
 */
export function DeviceNameDialog({
  device,
  mode,
  open,
  onOpenChange,
  onDone,
}: DeviceDialogProps & { mode: "approve" | "rename" }) {
  const invalidate = useInvalidateDevices();
  const [name, setName] = useState(device.name);
  const [problem, setProblem] = useState<string | null>(null);
  const mutation = useMutation({
    mutationFn: () =>
      mode === "approve" ? approveDevice(device.id, name) : renameDevice(device.id, name),
    onSuccess: async (updated) => {
      await invalidate();
      onDone?.(updated);
      close(false);
    },
  });

  function close(next: boolean) {
    if (!next) {
      setName(device.name);
      setProblem(null);
      mutation.reset();
    }
    onOpenChange(next);
  }

  const approving = mode === "approve";
  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent>
        <form
          className="grid gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            const invalid = validateDeviceName(name);
            setProblem(invalid);
            if (!invalid) {
              mutation.mutate();
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>
              {approving ? `Approve ${device.address}` : `Rename ${deviceLabel(device)}`}
            </DialogTitle>
            <DialogDescription>
              {approving
                ? "Flowalyzer will store flows from this device from now on. Give it a name you will recognize in reports."
                : "The new name is used in reports and filters."}
            </DialogDescription>
          </DialogHeader>
          <FormError message={problem ?? errorText(mutation.error)} />
          <Field
            id={`device-name-${device.id}`}
            label="Device name"
            autoComplete="off"
            required
            maxLength={MAX_DEVICE_NAME_LENGTH}
            placeholder="For example, Main router"
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={mutation.isPending}>
              {approving ? "Approve" : "Rename"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** A dialog that confirms deleting a device. */
export function DeleteDeviceDialog({ device, open, onOpenChange, onDone }: DeviceDialogProps) {
  const invalidate = useInvalidateDevices();
  const mutation = useMutation({
    mutationFn: () => deleteDevice(device.id),
    onSuccess: async () => {
      await invalidate();
      onDone?.(device);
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
          <DialogTitle>Delete {deviceLabel(device)}?</DialogTitle>
          <DialogDescription>
            Flowalyzer forgets this device and its name. Flows already stored are kept. If the
            device is still sending flows, it will show up again as a new pending device.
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
            Delete device
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
