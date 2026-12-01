import { useQuery } from "@tanstack/react-query";
import { cn } from "cn";
import {
  CircleCheckIcon,
  CircleHelpIcon,
  CircleXIcon,
  RefreshCwIcon,
  TriangleAlertIcon,
} from "lucide-react";
import type * as React from "react";
import { AddDevicePanel } from "@/components/add-device";
import { errorText, FormError } from "@/components/form-error";
import { InterfaceRoles } from "@/components/interface-roles";
import { InternetRequiredNotice } from "@/components/internet-required-notice";
import { PendingDevices } from "@/components/pending-devices";
import { CollectionSettings } from "@/components/settings/collection-settings";
import { OrganizationSettings } from "@/components/settings/organization-settings";
import { ReferenceDataSettings } from "@/components/settings/reference-data-settings";
import { RetentionSettings } from "@/components/settings/retention-settings";
import { SetupForm } from "@/components/setup-form";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchReferenceData, geoDataOffline, geoKeyRejected, type ReferenceData } from "@/lib/api";
import { displayName, type User } from "@/lib/auth";
import { deviceLabel, devicesQueryOptions, partitionDevices } from "@/lib/devices";
import { allInterfacesQueryOptions, summarizeRoles, unconfirmedMessage } from "@/lib/interfaces";
import { formatListenAddrs, referenceDataQueryKey, settingsQueryOptions } from "@/lib/settings";
import {
  type CheckStatus,
  databasesDown,
  formatBytes,
  type StepId,
  systemCheckQueryOptions,
} from "@/lib/setup-wizard";
import { RestoreBackup } from "./restore-backup";
import { StepNav, Waiting } from "./wizard-layout";

/** Navigation callbacks every step gets. */
export interface StepProps {
  onBack?: () => void;
  /** Moves to the next step; skipped says the step was skipped, not done. */
  onNext: (options?: { skipped?: boolean }) => void;
  /** Set while settings forms on the step have unsaved changes. */
  unsaved: boolean;
}

const unsavedNote = "Save your changes to continue.";

// ---------------------------------------------------------------- Welcome

const statusIcons: Record<
  CheckStatus,
  { icon: typeof CircleCheckIcon; className: string; label: string }
> = {
  ok: { icon: CircleCheckIcon, className: "text-emerald-600 dark:text-emerald-400", label: "OK" },
  warning: {
    icon: TriangleAlertIcon,
    className: "text-amber-600 dark:text-amber-400",
    label: "Warning",
  },
  failed: { icon: CircleXIcon, className: "text-destructive", label: "Problem" },
  unknown: { icon: CircleHelpIcon, className: "text-muted-foreground", label: "Unknown" },
};

function CheckRow({
  status,
  title,
  detail,
  message,
}: {
  status: CheckStatus;
  title: string;
  detail: React.ReactNode;
  message?: string;
}) {
  const { icon: Icon, className, label } = statusIcons[status];
  return (
    <li className="flex items-start gap-3 py-3">
      <Icon aria-hidden="true" className={cn("mt-0.5 size-5 shrink-0", className)} />
      <div className="min-w-0 space-y-0.5 text-sm">
        <p className="font-medium">
          {title} <span className="sr-only">: {label}</span>
        </p>
        <p className="text-muted-foreground">{detail}</p>
        {message && (
          <p className={status === "failed" ? "text-destructive" : undefined}>{message}</p>
        )}
      </div>
    </li>
  );
}

/**
 * Step 1: what the wizard does, and a check of the databases, memory, and
 * disk. On a fresh install it also offers to restore a backup instead, when
 * onRestored is set.
 */
export function WelcomeStep({ onNext, onRestored }: StepProps & { onRestored?: () => void }) {
  const check = useQuery(systemCheckQueryOptions);
  const data = check.data;
  // A failed check doesn't block the wizard: the error is shown, and the
  // databases are checked again by every later step.
  const blocked = check.isPending || (data !== undefined && databasesDown(data));

  return (
    <div className="space-y-6">
      <p className="text-muted-foreground">
        Eddymeter collects NetFlow and IPFIX from your routers and shows who uses your network and
        how. This wizard takes a few minutes: you create an admin account, choose a few settings,
        and connect your first router. Everything can be changed later in Settings.
      </p>
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="space-y-1">
              <CardTitle>System check</CardTitle>
              <CardDescription>
                Eddymeter needs both databases, at least 4 GiB of memory (8 GiB recommended), and
                disk space for flow data.
              </CardDescription>
            </div>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={check.isFetching}
              onClick={() => void check.refetch()}
            >
              <RefreshCwIcon
                data-icon="inline-start"
                className={check.isFetching ? "animate-spin" : ""}
              />
              Check again
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          <FormError message={errorText(check.error)} />
          {check.isPending && <Waiting>Checking this server…</Waiting>}
          {data && (
            <ul className="divide-y" aria-live="polite">
              {data.databases.map((db) => (
                <CheckRow
                  key={db.name}
                  status={db.status}
                  title={db.name}
                  detail={
                    db.status === "ok"
                      ? `Reachable, version ${db.version}`
                      : db.status === "unknown"
                        ? "Not checked"
                        : "Not reachable"
                  }
                  message={db.message}
                />
              ))}
              <CheckRow
                status={data.memory.status}
                title="Memory"
                detail={
                  data.memory.total_bytes > 0
                    ? `${formatBytes(data.memory.total_bytes)} total, ${formatBytes(data.memory.available_bytes)} available`
                    : "Unknown"
                }
                message={data.memory.message}
              />
              <CheckRow
                status={data.disk.status}
                title="Disk"
                detail={
                  data.disk.total_bytes > 0 ? (
                    <>
                      {formatBytes(data.disk.free_bytes)} free of{" "}
                      {formatBytes(data.disk.total_bytes)} on the file system holding{" "}
                      <span className="font-mono">{data.disk.path}</span>
                    </>
                  ) : (
                    "Unknown"
                  )
                }
                message={data.disk.message}
              />
            </ul>
          )}
        </CardContent>
      </Card>
      {onRestored && <RestoreBackup onRestored={onRestored} />}
      <StepNav
        onNext={() => onNext()}
        nextLabel="Get started"
        nextDisabled={blocked}
        note={
          data && blocked
            ? "Eddymeter can't continue until both databases are reachable."
            : data?.status === "warning" || data?.status === "failed"
              ? "You can continue, but Eddymeter may be slow or run out of space."
              : undefined
        }
      />
    </div>
  );
}

// ---------------------------------------------------------------- Admin

/** Step 2: create the first admin account, which signs the admin in. */
export function AdminStep({
  user,
  onBack,
  onNext,
  onCreated,
}: StepProps & { user: User | null; onCreated: (user: User) => void }) {
  if (!user) {
    return (
      <div className="space-y-6">
        <p className="text-muted-foreground">
          Admins can change settings, approve devices, and manage users. You can add more admins and
          read-only viewers later.
        </p>
        <Card className="max-w-md">
          <CardContent>
            <SetupForm onCreated={onCreated} />
          </CardContent>
        </Card>
        <StepNav onBack={onBack} />
      </div>
    );
  }
  return (
    <div className="space-y-6">
      <p>
        You're signed in as <strong>{displayName(user)}</strong> ({user.username}). Add more users
        later on the Users page.
      </p>
      <StepNav onBack={onBack} onNext={() => onNext()} />
    </div>
  );
}

// ---------------------------------------------------------------- Settings steps

function useSettings() {
  const settings = useQuery(settingsQueryOptions);
  return settings;
}

function SettingsLoading({ error }: { error: unknown }) {
  return error ? <FormError message={errorText(error)} /> : <Waiting>Loading settings…</Waiting>;
}

/** Step 3: the organization's name and time zone. */
export function OrganizationStep({ onBack, onNext, unsaved }: StepProps) {
  const settings = useSettings();
  return (
    <div className="space-y-6">
      {settings.data ? (
        <OrganizationSettings data={settings.data} canEdit />
      ) : (
        <SettingsLoading error={settings.error} />
      )}
      <StepNav
        onBack={onBack}
        onNext={() => onNext()}
        nextDisabled={unsaved || !settings.data}
        note={unsaved ? unsavedNote : undefined}
      />
    </div>
  );
}

/** Step 4: flow listener ports and retention. */
export function CollectionStep({ onBack, onNext, unsaved }: StepProps) {
  const settings = useSettings();
  return (
    <div className="space-y-6">
      <p className="text-muted-foreground">
        The defaults suit most networks: NetFlow and IPFIX are received on UDP 2055 and 4739, sFlow
        on UDP 6343, and flows are kept for 30 days.
      </p>
      {settings.data ? (
        <>
          <CollectionSettings data={settings.data} canEdit />
          <RetentionSettings data={settings.data} canEdit showStorage />
        </>
      ) : (
        <SettingsLoading error={settings.error} />
      )}
      <StepNav
        onBack={onBack}
        onNext={() => onNext()}
        nextDisabled={unsaved || !settings.data}
        note={unsaved ? unsavedNote : undefined}
      />
    </div>
  );
}

/** How often the reference data status is reloaded while a download runs. */
const referencePollMs = 2000;

/** Reports whether reference data is still being downloaded. */
export function referenceDataDownloading(data: ReferenceData | undefined): boolean {
  return !data || data.checking || data.datasets.some((d) => d.state === "pending");
}

/** Step 5: reference data download status, or what is limited offline. */
export function ReferenceDataStep({ onBack, onNext, unsaved }: StepProps) {
  const settings = useSettings();
  const status = useQuery({
    queryKey: referenceDataQueryKey,
    queryFn: ({ signal }) => fetchReferenceData(signal),
    refetchInterval: (query) =>
      referenceDataDownloading(query.state.data) ? referencePollMs : false,
  });
  const offline = status.data ? geoDataOffline(status.data) : false;
  const rejected = status.data ? geoKeyRejected(status.data) : false;
  const downloading = referenceDataDownloading(status.data);

  return (
    <div className="space-y-6">
      <div aria-live="polite">
        {status.isSuccess && rejected ? (
          <div className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-sm text-amber-800 dark:text-amber-300">
            <TriangleAlertIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
            <p>
              The AS and country source didn't accept the saved key or token, so its data couldn't
              be downloaded. Check it below with <strong>Test credentials</strong>, or choose
              another source.
            </p>
          </div>
        ) : status.isSuccess && offline ? (
          <InternetRequiredNotice>
            Eddymeter couldn't download its IP database, so AS numbers, network names, and countries
            show as unknown. Flows are still collected and everything else works. The download is
            retried automatically, or use <strong>Check for updates now</strong> once this server
            can reach the internet.
          </InternetRequiredNotice>
        ) : status.isSuccess && downloading ? (
          <Waiting>Downloading reference data…</Waiting>
        ) : status.isSuccess ? (
          <p className="flex items-center gap-2 text-sm">
            <CircleCheckIcon
              aria-hidden="true"
              className="size-4 text-emerald-600 dark:text-emerald-400"
            />
            Reference data is ready.
          </p>
        ) : null}
      </div>
      {settings.data ? (
        <ReferenceDataSettings data={settings.data} canEdit />
      ) : (
        <SettingsLoading error={settings.error} />
      )}
      <StepNav
        onBack={onBack}
        onNext={() => onNext()}
        nextDisabled={unsaved || !settings.data}
        note={
          unsaved
            ? unsavedNote
            : downloading && !offline
              ? "You can go on; the download continues in the background."
              : undefined
        }
      />
    </div>
  );
}

// ---------------------------------------------------------------- Device

/**
 * Step 6: how to point a router at this server, then the devices that
 * start sending flows, for approval.
 */
export function DeviceStep({ onBack, onNext }: StepProps) {
  const devices = useQuery(devicesQueryOptions);
  const { pending, others } = partitionDevices(devices.data ?? []);
  const approved = others.filter((d) => d.status === "approved");

  return (
    <div className="space-y-6">
      <Card>
        <CardHeader>
          <CardTitle>Point a router at Eddymeter</CardTitle>
          <CardDescription>
            Configure your router to send flows to this server. Choose your device to see how, with
            this server's address filled in.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <AddDevicePanel />
        </CardContent>
      </Card>

      <Card className={pending.length > 0 ? "ring-2 ring-primary/40" : undefined}>
        <CardHeader>
          <CardTitle>Devices sending flows</CardTitle>
          <CardDescription>
            A device appears here a few seconds after its first flows arrive. Approve it and give it
            a name; its flows are discarded until you do.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <FormError message={errorText(devices.error)} />
          {approved.length > 0 && (
            <ul className="space-y-1 text-sm">
              {approved.map((d) => (
                <li key={d.id} className="flex items-center gap-2">
                  <CircleCheckIcon
                    aria-hidden="true"
                    className="size-4 text-emerald-600 dark:text-emerald-400"
                  />
                  <span>
                    <strong>{deviceLabel(d)}</strong>{" "}
                    <span className="font-mono text-muted-foreground">({d.address})</span> is
                    approved.
                  </span>
                </li>
              ))}
            </ul>
          )}
          {pending.length > 0 ? (
            <PendingDevices devices={pending} canManage />
          ) : (
            approved.length === 0 && <Waiting>Waiting for the first flows…</Waiting>
          )}
        </CardContent>
      </Card>

      <StepNav
        onBack={onBack}
        onNext={() => onNext()}
        nextDisabled={approved.length === 0}
        note={approved.length === 0 ? "Approve a device to continue." : undefined}
        skip={
          approved.length === 0
            ? {
                onSkip: () => onNext({ skipped: true }),
                warning: (
                  <>
                    Without an approved device, Eddymeter has no traffic to show. You can add one
                    later on the Devices page, or finish this step from the banner at the top of
                    every page.
                  </>
                ),
              }
            : undefined
        }
      />
    </div>
  );
}

// ---------------------------------------------------------------- Interfaces

/** Step 7: confirm the suggested WAN and LAN roles of each approved device. */
export function InterfacesStep({ onBack, onNext }: StepProps) {
  const devices = useQuery(devicesQueryOptions);
  const interfaces = useQuery(allInterfacesQueryOptions);
  const approved = (devices.data ?? [])
    .filter((d) => d.status === "approved")
    .sort((a, b) => a.name.localeCompare(b.name) || a.id - b.id);
  // Roles matter only to devices that derive direction from interfaces; the
  // step is done when every interface of those has a confirmed role.
  const ids = new Set(approved.filter((d) => d.direction_from === "interfaces").map((d) => d.id));
  const summary = summarizeRoles((interfaces.data ?? []).filter((i) => ids.has(i.device_id)));
  const done =
    approved.length > 0 &&
    (ids.size === 0 || (summary.total > 0 && summary.unassigned === 0 && summary.suggested === 0));
  const remaining = unconfirmedMessage(summary);

  return (
    <div className="space-y-6">
      <div className="space-y-2 text-sm">
        <p>
          Eddymeter works out which way traffic goes from the <strong>role</strong> of each
          interface it crosses: <strong>WAN</strong> faces the internet, <strong>LAN</strong> faces
          your own networks, and <strong>Ignore</strong> leaves an interface's traffic out.
        </p>
        <p className="text-muted-foreground">
          Roles decide what counts as downloads and uploads, which hosts are yours, and which
          traffic is internal, so totals are only right once every interface has one. Eddymeter
          suggests roles from interface names and traffic; check them and accept or change them. You
          can change roles later on each device's page, and reports follow, including past ones.
        </p>
      </div>
      <FormError message={errorText(devices.error ?? interfaces.error)} />
      {devices.isSuccess && approved.length === 0 && (
        <p className="text-sm text-muted-foreground">
          No device is approved yet, so there are no interfaces to set up. Go back to add one, or
          skip this step for now.
        </p>
      )}
      {approved.map((device) => (
        <Card key={device.id}>
          <CardHeader>
            <CardTitle>{deviceLabel(device)}</CardTitle>
            <CardDescription>
              <span className="font-mono">{device.address}</span>
              {device.direction_from === "addresses" &&
                " · Derives direction from addresses, so only the Ignore role matters."}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <InterfaceRoles deviceId={device.id} canManage warn={false} />
          </CardContent>
        </Card>
      ))}
      <StepNav
        onBack={onBack}
        onNext={() => onNext()}
        nextDisabled={!done}
        note={!done && remaining ? remaining : undefined}
        skip={
          done
            ? undefined
            : {
                onSkip: () => onNext({ skipped: true }),
                warning: (
                  <>
                    Until every interface has a role, traffic through it has an unknown direction
                    and totals may be wrong. You can set roles later on each device's page.
                  </>
                ),
              }
        }
      />
    </div>
  );
}

// ---------------------------------------------------------------- Done

/** Step 8: a summary of the setup, and the button that finishes it. */
export function DoneStep({
  onBack,
  skipped,
  onFinish,
  finishing,
  error,
}: Omit<StepProps, "onNext"> & {
  skipped: StepId[];
  onFinish: () => void;
  finishing: boolean;
  error: unknown;
}) {
  const settings = useQuery(settingsQueryOptions);
  const devices = useQuery(devicesQueryOptions);
  const s = settings.data?.settings;
  const approved = (devices.data ?? []).filter((d) => d.status === "approved");

  return (
    <div className="space-y-6">
      <p>Eddymeter is ready. Here is what you set up:</p>
      {s && (
        <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Organization</dt>
          <dd>{s.organization.name || "—"}</dd>
          <dt className="text-muted-foreground">Time zone</dt>
          <dd>{s.organization.time_zone || "Each person's browser time zone"}</dd>
          <dt className="text-muted-foreground">Flow ports</dt>
          <dd className="font-mono">
            UDP {formatListenAddrs(s.collection.listen_addrs).split("\n").join(", ")}
          </dd>
          <dt className="text-muted-foreground">sFlow ports</dt>
          <dd className="font-mono">
            {s.collection.sflow_listen_addrs.length > 0
              ? `UDP ${formatListenAddrs(s.collection.sflow_listen_addrs).split("\n").join(", ")}`
              : "None"}
          </dd>
          <dt className="text-muted-foreground">Flow records kept</dt>
          <dd>{s.retention.flow_days} days</dd>
          <dt className="text-muted-foreground">Hourly totals kept</dt>
          <dd>{s.retention.hourly_days.toLocaleString("en-US")} days</dd>
          <dt className="text-muted-foreground">Devices</dt>
          <dd>
            {approved.length > 0 ? approved.map((d) => deviceLabel(d)).join(", ") : "None yet"}
          </dd>
        </dl>
      )}
      {skipped.length > 0 && (
        <div className="flex items-start gap-2 rounded-lg border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-sm text-amber-800 dark:text-amber-300">
          <TriangleAlertIcon aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          <p>
            You skipped{" "}
            {skipped.includes("device") && skipped.includes("interfaces")
              ? "adding a device and confirming interface roles"
              : skipped.includes("device")
                ? "adding a device"
                : "confirming interface roles"}
            . A banner at the top of every page takes you back to finish.
          </p>
        </div>
      )}
      <p className="text-sm text-muted-foreground">
        Everything here can be changed later in Settings and on the Devices page.
      </p>
      <FormError message={errorText(error)} />
      <StepNav
        onBack={onBack}
        onNext={onFinish}
        nextLabel={finishing ? "Finishing…" : "Finish setup"}
        pending={finishing}
      />
    </div>
  );
}
