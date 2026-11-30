import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { DeviceNameDialog } from "@/components/device-dialogs";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { type Device, devicesQueryKey, formatAgo, formatRate, ignoreDevice } from "@/lib/devices";
import { formatDateTime, useTimeZone } from "@/lib/settings";

interface PendingDevicesProps {
  /** Devices waiting for approval, in display order. */
  devices: Device[];
  /** Shows the Approve and Ignore buttons; only admins can use them. */
  canManage: boolean;
  /** Called after a device is approved, for example to move on in a wizard. */
  onApproved?: (device: Device) => void;
  /** Shown when no device is waiting. */
  emptyMessage?: string;
}

/**
 * The devices that have started sending flows and are waiting for an admin to
 * approve and name them, or to ignore them. Their flows are discarded until
 * then. Used on the Devices page and in the setup wizard.
 */
export function PendingDevices({
  devices,
  canManage,
  onApproved,
  emptyMessage = "No devices are waiting for approval.",
}: PendingDevicesProps) {
  const queryClient = useQueryClient();
  const timeZone = useTimeZone();
  const [approving, setApproving] = useState<Device | null>(null);
  const ignore = useMutation({
    mutationFn: (device: Device) => ignoreDevice(device.id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: devicesQueryKey }),
  });

  if (devices.length === 0) {
    return <p className="text-sm text-muted-foreground">{emptyMessage}</p>;
  }

  return (
    <div className="space-y-3">
      <FormError message={errorText(ignore.error)} />
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Address</TableHead>
            <TableHead>Sending</TableHead>
            <TableHead className="text-right">Packet rate</TableHead>
            <TableHead>First seen</TableHead>
            {canManage && (
              <TableHead className="text-right">
                <span className="sr-only">Actions</span>
              </TableHead>
            )}
          </TableRow>
        </TableHeader>
        <TableBody>
          {devices.map((device) => (
            <TableRow key={device.id}>
              <TableCell className="font-mono font-medium">{device.address}</TableCell>
              <TableCell>{device.protocol || "Unknown"}</TableCell>
              <TableCell className="text-right tabular-nums">
                {formatRate(device.packet_rate)}
              </TableCell>
              <TableCell
                className="text-muted-foreground"
                title={formatDateTime(device.first_seen, timeZone)}
              >
                {formatAgo(device.first_seen)}
              </TableCell>
              {canManage && (
                <TableCell className="text-right">
                  <div className="flex justify-end gap-2">
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={ignore.isPending}
                      onClick={() => ignore.mutate(device)}
                      aria-label={`Ignore ${device.address}`}
                    >
                      Ignore
                    </Button>
                    <Button
                      size="sm"
                      onClick={() => setApproving(device)}
                      aria-label={`Approve ${device.address}`}
                    >
                      Approve…
                    </Button>
                  </div>
                </TableCell>
              )}
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {approving && (
        <DeviceNameDialog
          device={approving}
          mode="approve"
          open
          onOpenChange={(open) => !open && setApproving(null)}
          onDone={onApproved}
        />
      )}
    </div>
  );
}
