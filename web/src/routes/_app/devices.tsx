import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { EllipsisIcon, PlusIcon } from "lucide-react";
import { useState } from "react";
import { AddDevicePanel } from "@/components/add-device";
import { DeleteDeviceDialog, DeviceNameDialog } from "@/components/device-dialogs";
import { HealthIndicator } from "@/components/device-health";
import { errorText, FormError } from "@/components/form-error";
import { PageContainer, PageHeader, TableCard } from "@/components/page-layout";
import { PendingDevices } from "@/components/pending-devices";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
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
  type Device,
  type DeviceStatus,
  deviceLabel,
  devicesQueryKey,
  devicesQueryOptions,
  formatAgo,
  formatRate,
  ignoreDevice,
  partitionDevices,
  unignoreDevice,
} from "@/lib/devices";
import {
  allInterfacesQueryOptions,
  type RoleSummary,
  roleAttention,
  summarizeRolesByDevice,
} from "@/lib/interfaces";
import { formatDateTime, useTimeZone } from "@/lib/settings";

export const Route = createFileRoute("/_app/devices")({
  loader: ({ context }) => context.queryClient.ensureQueryData(devicesQueryOptions),
  component: DevicesPage,
});

const statusBadges: Record<
  DeviceStatus,
  { label: string; variant: "success" | "warning" | "secondary" }
> = {
  pending: { label: "Pending", variant: "warning" },
  approved: { label: "Approved", variant: "success" },
  ignored: { label: "Ignored", variant: "secondary" },
};

type DialogState = { kind: "approve" | "rename" | "delete"; device: Device } | null;

function DevicesPage() {
  const { user } = Route.useRouteContext();
  const canManage = user.role === "admin";
  const devices = useQuery(devicesQueryOptions);
  const { pending, others } = partitionDevices(devices.data ?? []);
  const noDevices = devices.isSuccess && devices.data.length === 0;
  const [adding, setAdding] = useState(false);

  return (
    <PageContainer>
      <PageHeader
        title="Devices"
        description="Routers and switches that send flows to Eddymeter. Flows from a device are stored only after an admin approves it."
        actions={
          !noDevices && (
            <Button onClick={() => setAdding(true)}>
              <PlusIcon />
              Add a device
            </Button>
          )
        }
      />

      <FormError message={errorText(devices.error)} />

      {noDevices && (
        <Card className="shadow-2xs">
          <CardHeader>
            <CardTitle>Add your first device</CardTitle>
            <CardDescription>
              Point a router at this server. It shows up below as soon as its first flows arrive.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <AddDevicePanel />
          </CardContent>
        </Card>
      )}

      <Dialog open={adding} onOpenChange={setAdding}>
        {/* Wide enough for a guide's longest commands (such as MikroTik's
            /ip traffic-flow lines) on common screens; on smaller ones, the
            commands scroll sideways inside their own box. */}
        <DialogContent className="max-h-[90vh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-3xl lg:max-w-4xl">
          <DialogHeader>
            <DialogTitle>Add a device</DialogTitle>
            <DialogDescription>
              Point a router at this server. It shows up under "Waiting for approval" as soon as its
              first flows arrive.
            </DialogDescription>
          </DialogHeader>
          <AddDevicePanel />
        </DialogContent>
      </Dialog>

      <Card className={pending.length > 0 ? "shadow-2xs ring-2 ring-primary/40" : "shadow-2xs"}>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            Waiting for approval
            {pending.length > 0 && <Badge variant="info">{pending.length}</Badge>}
          </CardTitle>
          <CardDescription>
            New devices appear here when they start sending flows. Their flows are discarded until
            {canManage ? " you approve them" : " an admin approves them"}.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <PendingDevices devices={pending} canManage={canManage} />
        </CardContent>
      </Card>

      <DeviceTable devices={others} canManage={canManage} />
    </PageContainer>
  );
}

function DeviceTable({ devices, canManage }: { devices: Device[]; canManage: boolean }) {
  const queryClient = useQueryClient();
  const timeZone = useTimeZone();
  const [dialog, setDialog] = useState<DialogState>(null);
  const interfaces = useQuery(allInterfacesQueryOptions);
  const roleSummaries = summarizeRolesByDevice(interfaces.data ?? []);
  const statusChange = useMutation({
    mutationFn: ({ device, action }: { device: Device; action: "ignore" | "unignore" }) =>
      action === "ignore" ? ignoreDevice(device.id) : unignoreDevice(device.id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: devicesQueryKey }),
  });

  if (devices.length === 0) {
    return null;
  }

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between">
        <h2 className="text-base font-semibold tracking-tight">All devices</h2>
        <span className="text-xs text-muted-foreground tabular-nums">
          {devices.length} {devices.length === 1 ? "device" : "devices"}
        </span>
      </div>
      <FormError message={errorText(statusChange.error)} />
      <TableCard className="shadow-2xs">
        <Table>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead>Name</TableHead>
              <TableHead>Address</TableHead>
              <TableHead>Status</TableHead>
              <TableHead>Health</TableHead>
              <TableHead>Interfaces</TableHead>
              <TableHead>Last seen</TableHead>
              <TableHead className="text-right">Flow rate</TableHead>
              {canManage && (
                <TableHead className="w-12">
                  <span className="sr-only">Actions</span>
                </TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {devices.map((device) => {
              const status = statusBadges[device.status];
              return (
                <TableRow key={device.id}>
                  <TableCell className="font-medium">
                    <Link
                      to="/devices/$deviceId"
                      params={{ deviceId: String(device.id) }}
                      className="underline-offset-4 hover:text-primary hover:underline"
                    >
                      {deviceLabel(device)}
                    </Link>
                  </TableCell>
                  <TableCell className="font-mono text-[13px]">{device.address}</TableCell>
                  <TableCell>
                    <Badge variant={status.variant}>{status.label}</Badge>
                  </TableCell>
                  <TableCell>
                    <HealthIndicator health={device.health} />
                  </TableCell>
                  <TableCell>
                    <InterfaceSummary device={device} summary={roleSummaries.get(device.id)} />
                  </TableCell>
                  <TableCell
                    className="text-muted-foreground"
                    title={formatDateTime(device.last_seen, timeZone)}
                  >
                    {formatAgo(device.last_seen)}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {formatRate(device.flow_rate)}
                  </TableCell>
                  {canManage && (
                    <TableCell>
                      <DropdownMenu>
                        <DropdownMenuTrigger
                          render={<Button variant="ghost" size="icon-sm" />}
                          aria-label={`Actions for ${device.name || device.address}`}
                        >
                          <EllipsisIcon />
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end" className="w-48">
                          {device.status === "approved" ? (
                            <>
                              <DropdownMenuItem
                                onClick={() => setDialog({ kind: "rename", device })}
                              >
                                Rename…
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                onClick={() => statusChange.mutate({ device, action: "ignore" })}
                              >
                                Ignore
                              </DropdownMenuItem>
                            </>
                          ) : (
                            <>
                              <DropdownMenuItem
                                onClick={() => setDialog({ kind: "approve", device })}
                              >
                                Approve…
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                onClick={() => statusChange.mutate({ device, action: "unignore" })}
                              >
                                Move to pending
                              </DropdownMenuItem>
                            </>
                          )}
                          <DropdownMenuSeparator />
                          <DropdownMenuItem
                            variant="destructive"
                            onClick={() => setDialog({ kind: "delete", device })}
                          >
                            Delete…
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  )}
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </TableCard>

      {(dialog?.kind === "approve" || dialog?.kind === "rename") && (
        <DeviceNameDialog
          device={dialog.device}
          mode={dialog.kind}
          open
          onOpenChange={(open) => !open && setDialog(null)}
        />
      )}
      {dialog?.kind === "delete" && (
        <DeleteDeviceDialog
          device={dialog.device}
          open
          onOpenChange={(open) => !open && setDialog(null)}
        />
      )}
    </div>
  );
}

/** The number of a device's interfaces, or how many of them need attention. */
function InterfaceSummary({ device, summary }: { device: Device; summary?: RoleSummary }) {
  if (!summary) {
    return <span className="text-muted-foreground">—</span>;
  }
  // Roles matter only to devices that derive direction from interfaces.
  const attention =
    device.status === "approved" && device.direction_from === "interfaces"
      ? roleAttention(summary)
      : null;
  if (attention) {
    return (
      <Link to="/devices/$deviceId" params={{ deviceId: String(device.id) }}>
        <Badge variant={attention.severity === "missing" ? "destructive" : "warning"}>
          {attention.text}
        </Badge>
      </Link>
    );
  }
  return (
    <Link
      to="/devices/$deviceId"
      params={{ deviceId: String(device.id) }}
      className="text-muted-foreground hover:text-primary hover:underline"
    >
      {summary.total}
    </Link>
  );
}
