import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Link } from "@tanstack/react-router";
import { ArrowLeftIcon } from "lucide-react";
import type * as React from "react";
import { DeviceHealthCard } from "@/components/device-health";
import { DeviceSetup } from "@/components/device-setup";
import { errorText, FormError } from "@/components/form-error";
import { InterfaceRoles } from "@/components/interface-roles";
import { SNMPSettingsCard } from "@/components/snmp-settings";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { INTERFACES_SECTION_ID } from "@/lib/device-health";
import { type Device, deviceLabel, deviceQueryOptions, formatAgo, formatRate } from "@/lib/devices";
import { formatDateTime, useTimeZone } from "@/lib/settings";

export const Route = createFileRoute("/_app/devices_/$deviceId")({
  component: DevicePage,
});

function DevicePage() {
  const { user } = Route.useRouteContext();
  const { deviceId } = Route.useParams();
  const id = Number(deviceId);
  const valid = Number.isInteger(id) && id > 0;
  const device = useQuery({ ...deviceQueryOptions(id), enabled: valid });

  return (
    <div className="space-y-6">
      <Link
        to="/devices"
        className="inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      >
        <ArrowLeftIcon className="size-4" />
        Devices
      </Link>
      {!valid && <FormError message="device not found" />}
      <FormError message={errorText(device.error)} />
      {device.data && (
        <>
          <DeviceSummary device={device.data} />
          <DeviceHealthCard deviceId={device.data.id} />
          <DeviceInterfaces device={device.data} canManage={user.role === "admin"} />
          <SNMPSettingsCard device={device.data} canManage={user.role === "admin"} />
          <DeviceSetup device={device.data} canManage={user.role === "admin"} />
        </>
      )}
    </div>
  );
}

const statusLabels: Record<Device["status"], string> = {
  pending: "Pending",
  approved: "Approved",
  ignored: "Ignored",
};

function DeviceSummary({ device }: { device: Device }) {
  const timeZone = useTimeZone();
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-semibold tracking-tight">{deviceLabel(device)}</h1>
        <Badge variant={device.status === "approved" ? "default" : "secondary"}>
          {statusLabels[device.status]}
        </Badge>
        {device.vendor_hint && <Badge variant="outline">{device.vendor_hint}</Badge>}
      </div>
      <Card>
        <CardContent>
          <dl className="grid grid-cols-2 gap-4 text-sm sm:grid-cols-4">
            <Item label="Address" value={<span className="font-mono">{device.address}</span>} />
            <Item label="Protocol" value={device.protocol || "—"} />
            <Item
              label="Last seen"
              value={
                <span title={formatDateTime(device.last_seen, timeZone)}>
                  {formatAgo(device.last_seen)}
                </span>
              }
            />
            <Item label="Flow rate" value={formatRate(device.flow_rate)} />
          </dl>
        </CardContent>
      </Card>
    </div>
  );
}

function DeviceInterfaces({ device, canManage }: { device: Device; canManage: boolean }) {
  return (
    <Card id={INTERFACES_SECTION_ID} className="scroll-mt-6">
      <CardHeader>
        <CardTitle>Interfaces</CardTitle>
        <CardDescription className="max-w-4xl">
          Each interface's role tells Flowalyzer which way traffic goes: from a LAN to a WAN
          interface is outbound, from a WAN to a LAN interface is inbound. WAN faces the internet,
          LAN faces your internal networks, and Ignore leaves an interface's traffic out. Flowalyzer
          suggests roles from interface names (including names read over SNMP) and traffic; a
          suggestion counts until {canManage ? "you change" : "an admin changes"} it, and is marked
          until confirmed.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <InterfaceRoles
          deviceId={device.id}
          canManage={canManage}
          warn={device.status === "approved"}
        />
      </CardContent>
    </Card>
  );
}

function Item({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="font-medium">{value}</dd>
    </div>
  );
}
