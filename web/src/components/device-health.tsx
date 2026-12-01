import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleCheckIcon, InfoIcon, TriangleAlertIcon, UnplugIcon } from "lucide-react";
import type * as React from "react";
import { FlowRateChart } from "@/components/flow-rate-chart";
import { errorText, FormError } from "@/components/form-error";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import {
  type DeviceHealth,
  deviceHealthQueryOptions,
  dismissPrefix,
  formatSamplingRate,
  formatShare,
  type HealthHint,
  type HintKind,
  healthLabels,
  INTERFACES_SECTION_ID,
  type PrefixSuggestion,
  restorePrefix,
} from "@/lib/device-health";
import {
  type Device,
  type DeviceLive,
  devicesQueryKey,
  formatAgo,
  formatRate,
  type HealthSummary,
} from "@/lib/devices";
import { formatDateTime, useTimeZone } from "@/lib/settings";
import { createSubnetLabel, subnetLabelsQueryOptions } from "@/lib/subnet-labels";

const statusStyles = {
  ok: {
    icon: CircleCheckIcon,
    variant: "success",
  },
  warning: {
    icon: TriangleAlertIcon,
    variant: "warning",
  },
  not_receiving: {
    icon: UnplugIcon,
    variant: "destructive",
  },
} as const;

export function HealthBadge({ health }: { health: HealthSummary }) {
  const style = statusStyles[health.status];
  const Icon = style.icon;
  return (
    <Badge variant={style.variant}>
      <Icon />
      {healthLabels[health.status]}
    </Badge>
  );
}

/** A device's health status for the devices list; a tooltip lists the reasons. */
export function HealthIndicator({ health }: { health: HealthSummary | undefined }) {
  if (!health) {
    return <span className="text-muted-foreground">—</span>;
  }
  const label =
    health.reasons.length > 0
      ? `Health: ${healthLabels[health.status]}. ${health.reasons.join(" ")}`
      : `Health: ${healthLabels[health.status]}`;
  if (health.reasons.length === 0) {
    return (
      <span role="img" aria-label={label}>
        <HealthBadge health={health} />
      </span>
    );
  }
  return (
    <Tooltip>
      <TooltipTrigger
        render={<button type="button" className="cursor-default rounded-4xl" />}
        aria-label={label}
      >
        <HealthBadge health={health} />
      </TooltipTrigger>
      <TooltipContent className="block max-w-sm">
        <ul className="list-disc space-y-1 pl-4">
          {health.reasons.map((r) => (
            <li key={r}>{r}</li>
          ))}
        </ul>
      </TooltipContent>
    </Tooltip>
  );
}

/** The device page's health card: collection counters, flow rate, sampling, and hints. */
export function DeviceHealthCard({
  deviceId,
  showOverviewStats = true,
  canManage = false,
  onOpenInterfaces,
}: {
  deviceId: number;
  /** Set false when the parent page already displays protocol, last seen, and flow rate above. */
  showOverviewStats?: boolean;
  /** Whether the user is an admin, who can act on hints (add suggested internal networks). */
  canManage?: boolean;
  /** Called when a counting hint links to interface roles (e.g. to switch tabs). */
  onOpenInterfaces?: () => void;
}) {
  const health = useQuery(deviceHealthQueryOptions(deviceId));
  return (
    <Card className="shadow-2xs">
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          Health
          {health.data && <HealthBadge health={health.data} />}
        </CardTitle>
        <CardDescription className="max-w-4xl">
          Whether this device's flows arrive and decode, and whether any of its traffic is likely
          counted twice or in the wrong direction.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-6">
        <FormError message={errorText(health.error)} />
        {health.data && (
          <HealthDetails
            health={health.data}
            showOverviewStats={showOverviewStats}
            canManage={canManage}
            onOpenInterfaces={onOpenInterfaces}
          />
        )}
      </CardContent>
    </Card>
  );
}

function HealthDetails({
  health,
  showOverviewStats,
  canManage,
  onOpenInterfaces,
}: {
  health: DeviceHealth;
  showOverviewStats: boolean;
  canManage: boolean;
  onOpenInterfaces?: () => void;
}) {
  const timeZone = useTimeZone();
  const { device } = health;
  const approved = device.status === "approved";
  return (
    <>
      {health.status !== "ok" && health.reasons.length > 0 && (
        <ul className="list-disc space-y-1 rounded-lg border border-warning/30 bg-warning/8 py-2.5 pr-3 pl-7 text-sm">
          {health.reasons.map((r) => (
            <li key={r}>{r}</li>
          ))}
        </ul>
      )}

      <section className="space-y-3" aria-labelledby="health-collection">
        <h3 id="health-collection" className="text-sm font-medium">
          Collection
        </h3>
        {showOverviewStats ? (
          <dl className="grid grid-cols-2 gap-4 text-sm sm:grid-cols-4">
            <Item label="Packets" value={formatRate(device.packet_rate)} />
            <Item label="Flows" value={formatRate(device.flow_rate)} />
            <Item
              label="Last packet"
              value={
                <span title={formatDateTime(device.last_seen, timeZone)}>
                  {formatAgo(device.last_seen)}
                </span>
              }
            />
            <Item label="Protocol" value={device.protocol || "—"} />
          </dl>
        ) : (
          <dl className="grid grid-cols-2 gap-4 text-sm sm:grid-cols-4">
            <Item label="Packets" value={formatRate(device.packet_rate)} />
          </dl>
        )}
        {device.live ? (
          <LiveCounters live={device.live} timeZone={timeZone} />
        ) : (
          <p className="text-sm text-muted-foreground">
            Error counters appear while the device is sending.
          </p>
        )}
      </section>

      {approved && (
        <section
          className="space-y-2 border-t border-border/60 pt-5"
          aria-labelledby="health-flow-rate"
        >
          <h3 id="health-flow-rate" className="text-sm font-medium">
            Flow rate, last 24 hours
          </h3>
          {health.flow_rate ? (
            <FlowRateChart points={health.flow_rate} timeZone={timeZone} />
          ) : (
            <p className="text-sm text-muted-foreground">The flow-rate history is unavailable.</p>
          )}
        </section>
      )}

      {approved && health.sampling_rates.length > 0 && (
        <section
          className="space-y-2 border-t border-border/60 pt-5"
          aria-labelledby="health-sampling"
        >
          <h3 id="health-sampling" className="text-sm font-medium">
            Sampling rate, last 24 hours
          </h3>
          <ul className="space-y-1 text-sm">
            {health.sampling_rates.map((s) => (
              <li key={s.rate}>
                <span className="font-medium">{formatSamplingRate(s.rate)}</span>
                <span className="text-muted-foreground">
                  {" "}
                  · {s.records.toLocaleString()} records · last seen{" "}
                  <span title={formatDateTime(s.last_seen, timeZone)}>
                    {formatAgo(s.last_seen)}
                  </span>
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}

      {approved && (
        <section
          className="space-y-3 border-t border-border/60 pt-5"
          aria-labelledby="health-hints"
        >
          <h3 id="health-hints" className="text-sm font-medium">
            Counting checks
          </h3>
          {health.checks_failed && (
            <p className="text-sm text-destructive">
              The traffic checks couldn't run. The server log has the details.
            </p>
          )}
          {!health.checks_failed && health.hints.length === 0 && (
            <p className="text-sm text-muted-foreground">
              {health.checked_at
                ? "No problems found in the last hour's traffic."
                : "The traffic checks haven't run yet."}
            </p>
          )}
          {health.hints.length > 0 && (
            <ul className="space-y-3">
              {health.hints.map((h) => (
                <HintItem
                  key={`${h.kind}-${h.other_device_id ?? 0}`}
                  hint={h}
                  device={device}
                  canManage={canManage}
                  onOpenInterfaces={onOpenInterfaces}
                />
              ))}
            </ul>
          )}
          {canManage && health.dismissed_prefixes.length > 0 && (
            <DismissedPrefixes deviceId={device.id} prefixes={health.dismissed_prefixes} />
          )}
          {health.checked_at && (
            <p className="text-xs text-muted-foreground">
              Checked {formatAgo(health.checked_at)}; the checks rerun every minute.
            </p>
          )}
        </section>
      )}
    </>
  );
}

function LiveCounters({ live, timeZone }: { live: DeviceLive; timeZone: string }) {
  const counters: [string, number][] = [
    ["Decode errors", live.decode_errors],
    ["Unsupported packets", live.unsupported],
    ["Template misses", live.template_misses],
    ["Dropped data sets", live.dropped_sets],
    ["Rejected templates", live.rejected_templates],
    ["Queue drops", live.queue_drops],
  ];
  return (
    <div className="space-y-3">
      <dl className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-3 lg:grid-cols-6">
        {counters.map(([label, n]) => (
          <div key={label} className="rounded-lg border border-border/70 bg-muted/30 px-3 py-2">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className="mt-0.5 font-medium tabular-nums">{n.toLocaleString()}</dd>
          </div>
        ))}
      </dl>
      <p className="text-xs text-muted-foreground">
        Counted since {formatDateTime(live.since, timeZone)}. Template misses are normal for a
        moment after the device or Eddymeter restarts: data arrives before its template and is
        decoded once the template arrives.
      </p>
      {live.last_error && (
        <p className="text-sm">
          <span className="text-muted-foreground">Latest problem</span>
          {live.last_error_at && (
            <span
              className="text-muted-foreground"
              title={formatDateTime(live.last_error_at, timeZone)}
            >
              {" "}
              ({formatAgo(live.last_error_at)})
            </span>
          )}
          <span className="text-muted-foreground">: </span>
          <span className="font-mono text-xs">{live.last_error}</span>
        </p>
      )}
    </div>
  );
}

/** Hints that interface roles can fix, which link to the interfaces section. */
const roleHints = new Set<HintKind>([
  "unassigned_interfaces",
  "no_wan",
  "overlapping_devices",
  "duplicate_records",
]);

function HintItem({
  hint,
  device,
  canManage,
  onOpenInterfaces,
}: {
  hint: HealthHint;
  device: Device;
  canManage: boolean;
  onOpenInterfaces?: () => void;
}) {
  const warning = hint.severity === "warning";
  const Icon = warning ? TriangleAlertIcon : InfoIcon;
  return (
    <li className="flex gap-3 text-sm">
      <Icon
        className={
          warning
            ? "mt-0.5 size-4 shrink-0 text-warning"
            : "mt-0.5 size-4 shrink-0 text-muted-foreground"
        }
        aria-label={warning ? "Warning" : "Note"}
      />
      <div className="space-y-1">
        <p className="font-medium">{hint.title}</p>
        <p className="text-muted-foreground">{hint.detail}</p>
        {hint.prefixes && hint.prefixes.length > 0 && (
          <PrefixSuggestions device={device} prefixes={hint.prefixes} canManage={canManage} />
        )}
        <p className="flex flex-wrap gap-x-4">
          {roleHints.has(hint.kind) && (
            <a
              href={`#${INTERFACES_SECTION_ID}`}
              onClick={onOpenInterfaces}
              className="text-primary underline-offset-4 hover:underline"
            >
              Interface roles
            </a>
          )}
          {hint.kind === "public_lan_prefixes" && (
            <Link to="/subnet-labels" className="text-primary underline-offset-4 hover:underline">
              Subnet labels
            </Link>
          )}
          {hint.other_device_id ? (
            <Link
              to="/devices/$deviceId"
              params={{ deviceId: String(hint.other_device_id) }}
              className="text-primary underline-offset-4 hover:underline"
            >
              The other device
            </Link>
          ) : null}
        </p>
      </div>
    </li>
  );
}

/**
 * The prefixes a public_lan_prefixes hint suggests. Admins can add each as a
 * subnet label marked internal, or dismiss it; viewers see the list only.
 */
function PrefixSuggestions({
  device,
  prefixes,
  canManage,
}: {
  device: Device;
  prefixes: PrefixSuggestion[];
  canManage: boolean;
}) {
  const queryClient = useQueryClient();
  // The health report and the devices list change with labels and dismissals.
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: devicesQueryKey }),
      queryClient.invalidateQueries({ queryKey: subnetLabelsQueryOptions.queryKey }),
    ]);
  const add = useMutation({
    mutationFn: (s: PrefixSuggestion) =>
      createSubnetLabel({
        name: s.label_name,
        description: `Added from the health check of ${device.name || device.address}.`,
        internal: true,
        cidrs: [s.prefix],
      }),
    onSuccess: refresh,
  });
  const dismiss = useMutation({
    mutationFn: (s: PrefixSuggestion) => dismissPrefix(device.id, s.prefix),
    onSuccess: refresh,
  });
  const busy = add.isPending || dismiss.isPending;
  return (
    <div className="space-y-2 py-1">
      <FormError message={errorText(add.error) ?? errorText(dismiss.error)} />
      <ul className="space-y-2" aria-label="Suggested internal networks">
        {prefixes.map((s) => (
          <li key={s.prefix} className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
            <span className="font-mono text-xs">{s.prefix}</span>
            <span className="text-muted-foreground">{formatShare(s.share)} of traffic</span>
            {canManage && (
              <span className="flex gap-2">
                <Button
                  size="sm"
                  variant="outline"
                  disabled={busy}
                  aria-label={`Add ${s.prefix} as an internal network`}
                  onClick={() => {
                    dismiss.reset();
                    add.mutate(s);
                  }}
                >
                  Add as internal network
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  aria-label={`Dismiss ${s.prefix}`}
                  onClick={() => {
                    add.reset();
                    dismiss.mutate(s);
                  }}
                >
                  Dismiss
                </Button>
              </span>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

/** The prefixes an admin dismissed from the internal-network suggestion, to suggest again. */
function DismissedPrefixes({ deviceId, prefixes }: { deviceId: number; prefixes: string[] }) {
  const queryClient = useQueryClient();
  const restore = useMutation({
    mutationFn: (prefix: string) => restorePrefix(deviceId, prefix),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: devicesQueryKey }),
  });
  return (
    <div className="space-y-1 text-xs text-muted-foreground">
      <FormError message={errorText(restore.error)} />
      <p>Dismissed internal-network suggestions:</p>
      <ul className="space-y-1">
        {prefixes.map((p) => (
          <li key={p} className="flex flex-wrap items-center gap-x-3">
            <span className="font-mono">{p}</span>
            <Button
              size="xs"
              variant="link"
              className="h-auto px-0"
              disabled={restore.isPending}
              aria-label={`Suggest ${p} again`}
              onClick={() => restore.mutate(p)}
            >
              Suggest again
            </Button>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Item({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="font-medium tabular-nums">{value}</dd>
    </div>
  );
}
