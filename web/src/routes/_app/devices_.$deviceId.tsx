import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import {
  ActivityIcon,
  ArrowLeftIcon,
  ArrowUpRightIcon,
  EllipsisIcon,
  NetworkIcon,
  SlidersHorizontalIcon,
} from "lucide-react";
import type * as React from "react";
import { useEffect, useState } from "react";
import { DeleteDeviceDialog, DeviceNameDialog } from "@/components/device-dialogs";
import { DeviceHealthCard, HealthBadge } from "@/components/device-health";
import { DeviceSetup } from "@/components/device-setup";
import { DirectionSetting } from "@/components/direction-setting";
import { errorText, FormError } from "@/components/form-error";
import { InterfaceRoles } from "@/components/interface-roles";
import { PageContainer, PageHeader } from "@/components/page-layout";
import { SNMPSettingsCard } from "@/components/snmp-settings";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { guideForVendorHint } from "@/lib/device-guides/registry";
import { INTERFACES_SECTION_ID } from "@/lib/device-health";
import {
  type Device,
  deviceLabel,
  deviceQueryOptions,
  devicesQueryKey,
  formatAgo,
  formatRate,
  ignoreDevice,
  unignoreDevice,
} from "@/lib/devices";
import { DEFAULT_VIEW, quoteValue, searchFromView } from "@/lib/explore";
import { deviceInterfacesQueryOptions, roleAttention, summarizeRoles } from "@/lib/interfaces";
import { formatDateTime, useTimeZone } from "@/lib/settings";
import { snmpQueryOptions } from "@/lib/snmp";

export const Route = createFileRoute("/_app/devices_/$deviceId")({
  component: DevicePage,
});

type DeviceTab = "health" | "interfaces" | "config";
type DialogState = "approve" | "rename" | "delete" | null;

function DevicePage() {
  const { user } = Route.useRouteContext();
  const canManage = user.role === "admin";
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { deviceId } = Route.useParams();
  const id = Number(deviceId);
  const valid = Number.isInteger(id) && id > 0;
  const device = useQuery({ ...deviceQueryOptions(id), enabled: valid });
  const interfaces = useQuery({ ...deviceInterfacesQueryOptions(id), enabled: valid });
  const [tab, setTab] = useState<DeviceTab>(() =>
    window.location.hash === `#${INTERFACES_SECTION_ID}` ? "interfaces" : "health",
  );
  const [dialog, setDialog] = useState<DialogState>(null);
  // The SNMP settings carry the vendor detected over SNMP, which the setup
  // card suggests a device type from; the SNMP card shares the query.
  const snmp = useQuery({ ...snmpQueryOptions(id), enabled: valid && tab === "config" });

  const statusChange = useMutation({
    mutationFn: (action: "ignore" | "unignore") =>
      action === "ignore" ? ignoreDevice(id) : unignoreDevice(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: devicesQueryKey });
      void queryClient.invalidateQueries({ queryKey: deviceQueryOptions(id).queryKey });
    },
  });

  useEffect(() => {
    const onHash = () => {
      if (window.location.hash === `#${INTERFACES_SECTION_ID}`) {
        setTab("interfaces");
      }
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  const ifaces = interfaces.data ?? [];
  const roleSummary = ifaces.length > 0 ? summarizeRoles(ifaces) : undefined;
  // Roles matter only to devices that derive direction from interfaces.
  const ifaceAttention =
    device.data?.status === "approved" && device.data.direction_from === "interfaces" && roleSummary
      ? roleAttention(roleSummary)
      : null;

  return (
    <PageContainer>
      {!valid && <FormError message="device not found" />}
      <FormError message={errorText(device.error) ?? errorText(statusChange.error)} />

      {device.data ? (
        <>
          <DeviceSummary
            device={device.data}
            canManage={canManage}
            onDialog={setDialog}
            onStatusChange={(action) => statusChange.mutate(action)}
          />

          <Tabs value={tab} onValueChange={(v) => setTab(v as DeviceTab)}>
            <TabsList>
              <TabsTrigger value="health">
                <ActivityIcon />
                Overview &amp; health
              </TabsTrigger>
              <TabsTrigger value="interfaces">
                <NetworkIcon />
                Interfaces
                {ifaceAttention ? (
                  <Badge
                    variant={ifaceAttention.severity === "missing" ? "destructive" : "warning"}
                    className="ml-1"
                  >
                    {ifaceAttention.severity === "missing"
                      ? roleSummary?.unassigned
                      : roleSummary?.suggested}
                  </Badge>
                ) : ifaces.length > 0 ? (
                  <span className="ml-0.5 text-xs text-muted-foreground tabular-nums">
                    {ifaces.length}
                  </span>
                ) : null}
              </TabsTrigger>
              <TabsTrigger value="config">
                <SlidersHorizontalIcon />
                SNMP &amp; setup
              </TabsTrigger>
            </TabsList>

            <TabsContent value="health">
              <DeviceHealthCard
                deviceId={device.data.id}
                showOverviewStats={false}
                canManage={canManage}
                onOpenInterfaces={() => setTab("interfaces")}
              />
            </TabsContent>

            <TabsContent value="interfaces" className="space-y-6">
              <DirectionSetting
                device={device.data}
                guide={guideForVendorHint(device.data.vendor_hint)}
                canManage={canManage}
              />
              <DeviceInterfaces device={device.data} canManage={canManage} />
            </TabsContent>

            <TabsContent value="config" className="space-y-6">
              <SNMPSettingsCard device={device.data} canManage={canManage} />
              <DeviceSetup
                device={device.data}
                canManage={canManage}
                detected={snmp.data?.detected ?? null}
              />
            </TabsContent>
          </Tabs>

          {(dialog === "approve" || dialog === "rename") && (
            <DeviceNameDialog
              device={device.data}
              mode={dialog}
              open
              onOpenChange={(open) => !open && setDialog(null)}
              onDone={() =>
                void queryClient.invalidateQueries({ queryKey: deviceQueryOptions(id).queryKey })
              }
            />
          )}
          {dialog === "delete" && (
            <DeleteDeviceDialog
              device={device.data}
              open
              onOpenChange={(open) => {
                if (!open) {
                  setDialog(null);
                }
              }}
              onDone={() => void navigate({ to: "/devices" })}
            />
          )}
        </>
      ) : (
        <Link
          to="/devices"
          className="inline-flex items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground"
        >
          <ArrowLeftIcon className="size-4" />
          Devices
        </Link>
      )}
    </PageContainer>
  );
}

const statusBadges: Record<
  Device["status"],
  { label: string; variant: "success" | "warning" | "secondary" }
> = {
  pending: { label: "Pending", variant: "warning" },
  approved: { label: "Approved", variant: "success" },
  ignored: { label: "Ignored", variant: "secondary" },
};

function DeviceSummary({
  device,
  canManage,
  onDialog,
  onStatusChange,
}: {
  device: Device;
  canManage: boolean;
  onDialog: (d: DialogState) => void;
  onStatusChange: (action: "ignore" | "unignore") => void;
}) {
  const timeZone = useTimeZone();
  const status = statusBadges[device.status];
  const exploreSearch = searchFromView({
    ...DEFAULT_VIEW,
    filter: `device = ${quoteValue(deviceLabel(device))}`,
    groupBy: ["direction"],
  });

  return (
    <div className="space-y-4">
      <PageHeader
        eyebrow={
          <Link
            to="/devices"
            className="inline-flex items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground"
          >
            <ArrowLeftIcon className="size-4" />
            Devices
          </Link>
        }
        title={
          <span className="flex flex-wrap items-center gap-2.5">
            <span>{deviceLabel(device)}</span>
            <Badge variant={status.variant}>{status.label}</Badge>
            {device.health && <HealthBadge health={device.health} />}
            {device.vendor_hint && <Badge variant="outline">{device.vendor_hint}</Badge>}
          </span>
        }
        actions={
          <div className="flex items-center gap-2">
            {device.status === "approved" && (
              <Link
                to="/explore"
                search={exploreSearch}
                className={buttonVariants({ variant: "outline", size: "sm" })}
              >
                Open in Explore
                <ArrowUpRightIcon data-icon="inline-end" />
              </Link>
            )}
            {canManage && (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={<Button variant="outline" size="icon-sm" />}
                  aria-label={`Actions for ${deviceLabel(device)}`}
                >
                  <EllipsisIcon />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-48">
                  {device.status === "approved" ? (
                    <>
                      <DropdownMenuItem onClick={() => onDialog("rename")}>
                        Rename…
                      </DropdownMenuItem>
                      <DropdownMenuItem onClick={() => onStatusChange("ignore")}>
                        Ignore
                      </DropdownMenuItem>
                    </>
                  ) : (
                    <>
                      <DropdownMenuItem onClick={() => onDialog("approve")}>
                        Approve…
                      </DropdownMenuItem>
                      {device.status === "ignored" && (
                        <DropdownMenuItem onClick={() => onStatusChange("unignore")}>
                          Move to pending
                        </DropdownMenuItem>
                      )}
                    </>
                  )}
                  <DropdownMenuSeparator />
                  <DropdownMenuItem variant="destructive" onClick={() => onDialog("delete")}>
                    Delete…
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>
        }
      />

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <StatCard label="Address" value={<span className="font-mono">{device.address}</span>} />
        <StatCard label="Protocol" value={device.protocol || "—"} />
        <StatCard
          label="Last seen"
          value={
            <span title={formatDateTime(device.last_seen, timeZone)}>
              {formatAgo(device.last_seen)}
            </span>
          }
        />
        <StatCard label="Flow rate" value={formatRate(device.flow_rate)} />
      </div>
    </div>
  );
}

function StatCard({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <Card size="sm" className="shadow-2xs">
      <CardContent className="space-y-0.5">
        <div className="text-xs text-muted-foreground">{label}</div>
        <div className="text-base font-medium tabular-nums">{value}</div>
      </CardContent>
    </Card>
  );
}

function DeviceInterfaces({ device, canManage }: { device: Device; canManage: boolean }) {
  return (
    <Card id={INTERFACES_SECTION_ID} className="scroll-mt-6 shadow-2xs">
      <CardHeader>
        <CardTitle>Interfaces</CardTitle>
        <CardDescription className="max-w-4xl">
          Each interface's role tells Eddymeter which way traffic goes: from a LAN to a WAN
          interface is outbound, from a WAN to a LAN interface is inbound. WAN faces the internet,
          LAN faces your internal networks, and Ignore leaves an interface's traffic out. Eddymeter
          suggests roles from interface names (including names read over SNMP) and traffic; a
          suggestion counts until {canManage ? "you change" : "an admin changes"} it, and is marked
          until confirmed.
          {device.direction_from === "addresses" &&
            " This device derives direction from addresses, so only the Ignore role affects its reports."}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <InterfaceRoles
          deviceId={device.id}
          canManage={canManage}
          warn={device.status === "approved" && device.direction_from === "interfaces"}
        />
      </CardContent>
    </Card>
  );
}
