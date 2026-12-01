import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleAlertIcon, CircleCheckIcon } from "lucide-react";
import type * as React from "react";
import { useState } from "react";
import { CommandBlock } from "@/components/command-block";
import { GuideText } from "@/components/device-guide";
import { errorText, FormError } from "@/components/form-error";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { type DeviceGuide, guideForDevice, type ScriptGuide } from "@/lib/device-guides/registry";
import { type Device, formatAgo } from "@/lib/devices";
import { exporterSetupQueryOptions } from "@/lib/exporter-setup";
import { interfacesQueryKey } from "@/lib/interfaces";
import { formatDateTime, useTimeZone } from "@/lib/settings";
import {
  AUTH_PROTOCOLS,
  deleteSNMP,
  formatSpeed,
  formFromSettings,
  keepsStoredSecrets,
  PRIV_PROTOCOLS,
  SECURITY_LEVELS,
  type SNMPForm,
  type SNMPInterface,
  type SNMPSettings,
  saveSNMP,
  snmpQueryKey,
  snmpQueryOptions,
  snmpScriptSetup,
  testSNMP,
  validateSNMPForm,
} from "@/lib/snmp";
import { useDebounced } from "@/lib/use-debounced";

/**
 * A device's optional SNMP polling: the latest poll's status for everyone,
 * and for admins the settings form, a Test button, and, for device types
 * whose guide writes them, commands that turn on read-only SNMP.
 */
export function SNMPSettingsCard({ device, canManage }: { device: Device; canManage: boolean }) {
  const query = useQuery(snmpQueryOptions(device.id));
  return (
    <Card>
      <CardHeader>
        <CardTitle>SNMP</CardTitle>
        <CardDescription className="max-w-4xl">
          Optional. Eddymeter can read interface names, descriptions, and speeds from the device
          over SNMP. Names typed in above always take precedence, and roles an admin set never
          change.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <FormError message={errorText(query.error)} />
        {query.data && (
          <>
            <SNMPStatus device={device} settings={query.data} canManage={canManage} />
            {canManage && (
              <SNMPSettingsForm
                // Start over when settings are added or removed.
                key={query.data.configured ? "configured" : "new"}
                device={device}
                saved={query.data}
              />
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

function SNMPStatus({
  device,
  settings,
  canManage,
}: {
  device: Device;
  settings: SNMPSettings;
  canManage: boolean;
}) {
  const timeZone = useTimeZone();
  if (!settings.configured) {
    return canManage ? null : (
      <p className="text-sm text-muted-foreground">SNMP is not set up for this device.</p>
    );
  }
  const minutes = Math.round(settings.interval_seconds / 60);
  let schedule = `Polling every ${minutes} minutes.`;
  if (!settings.enabled) {
    schedule = "Polling is off.";
  } else if (device.status !== "approved") {
    schedule = "Polling starts once the device is approved.";
  }
  const time = (value: string) => (
    <span title={formatDateTime(value, timeZone)}>{formatAgo(value)}</span>
  );

  return (
    <div className="space-y-2 text-sm">
      <p className="text-muted-foreground">
        {schedule}{" "}
        {settings.last_poll === null ? (
          "Not polled yet."
        ) : settings.last_error === "" ? (
          <>
            Last polled {time(settings.last_poll)}: {settings.interfaces}{" "}
            {settings.interfaces === 1 ? "interface" : "interfaces"} found.
          </>
        ) : (
          <>Last polled {time(settings.last_poll)}.</>
        )}
      </p>
      {settings.last_error !== "" && (
        <Alert variant="destructive">
          <CircleAlertIcon />
          <AlertTitle>The latest poll failed</AlertTitle>
          <AlertDescription>
            <p>{settings.last_error}</p>
            {settings.last_success && <p>It last succeeded {time(settings.last_success)}.</p>}
          </AlertDescription>
        </Alert>
      )}
    </div>
  );
}

function SNMPSettingsForm({ device, saved }: { device: Device; saved: SNMPSettings }) {
  const queryClient = useQueryClient();
  const [form, setForm] = useState<SNMPForm>(() => formFromSettings(saved));
  const [problem, setProblem] = useState<string | null>(null);
  const update = (change: Partial<SNMPForm>) => {
    setForm((old) => ({ ...old, ...change }));
    setProblem(null);
  };

  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: snmpQueryKey(device.id) }),
      queryClient.invalidateQueries({ queryKey: interfacesQueryKey }),
    ]);
  const save = useMutation({
    mutationFn: () => saveSNMP(device.id, form),
    onSuccess: (updated) => {
      queryClient.setQueryData(snmpQueryKey(device.id), updated);
      // The first poll runs right after saving; look again shortly.
      setTimeout(() => void refresh(), 3_000);
    },
  });
  const remove = useMutation({
    mutationFn: () => deleteSNMP(device.id),
    onSuccess: () => refresh(),
  });
  const test = useMutation({ mutationFn: () => testSNMP(device.id, form) });

  const run = (action: () => void) => {
    const invalid = validateSNMPForm(form, saved);
    if (invalid) {
      setProblem(invalid);
      return;
    }
    action();
  };
  const busy = save.isPending || test.isPending || remove.isPending;
  // Stored secrets are reused only with the same address and user.
  const sameVersion = keepsStoredSecrets(form, saved);
  const keepHint = "Set. Leave empty to keep it.";

  return (
    <div className="space-y-5">
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          run(() => save.mutate());
        }}
      >
        <label htmlFor="snmp-enabled" className="flex cursor-pointer items-center gap-2 text-sm">
          <Checkbox
            id="snmp-enabled"
            checked={form.enabled}
            onChange={(e) => update({ enabled: e.target.checked })}
          />
          Poll this device every {Math.round(saved.interval_seconds / 60)} minutes
        </label>

        <div className="grid max-w-3xl gap-4 sm:grid-cols-2">
          <Choice
            id="snmp-version"
            label="Version"
            value={form.version}
            items={[
              { value: "v2c", label: "SNMP v2c (community)" },
              { value: "v3", label: "SNMPv3 (user)" },
            ]}
            onChange={(version) => update({ version })}
          />
          {form.version === "v2c" ? (
            <Secret
              id="snmp-community"
              label="Community"
              value={form.community}
              isSet={sameVersion && saved.community_set}
              keepHint={keepHint}
              onChange={(community) => update({ community })}
            />
          ) : (
            <TextField
              id="snmp-username"
              label="User name"
              value={form.username}
              onChange={(username) => update({ username })}
            />
          )}
        </div>

        {form.version === "v3" && (
          <div className="grid max-w-3xl gap-4 sm:grid-cols-2">
            <Choice
              id="snmp-security-level"
              label="Security level"
              value={form.security_level}
              items={SECURITY_LEVELS}
              onChange={(security_level) => update({ security_level })}
            />
            <div className="hidden sm:block" />
            {form.security_level !== "noAuthNoPriv" && (
              <>
                <Choice
                  id="snmp-auth-protocol"
                  label="Authentication protocol"
                  value={form.auth_protocol}
                  items={AUTH_PROTOCOLS}
                  onChange={(auth_protocol) => update({ auth_protocol })}
                />
                <Secret
                  id="snmp-auth-key"
                  label="Authentication key"
                  value={form.auth_key}
                  isSet={sameVersion && saved.auth_key_set}
                  keepHint={keepHint}
                  onChange={(auth_key) => update({ auth_key })}
                />
              </>
            )}
            {form.security_level === "authPriv" && (
              <>
                <Choice
                  id="snmp-priv-protocol"
                  label="Privacy protocol"
                  value={form.priv_protocol}
                  items={PRIV_PROTOCOLS}
                  onChange={(priv_protocol) => update({ priv_protocol })}
                />
                <Secret
                  id="snmp-priv-key"
                  label="Privacy key"
                  value={form.priv_key}
                  isSet={sameVersion && saved.priv_key_set}
                  keepHint={keepHint}
                  onChange={(priv_key) => update({ priv_key })}
                />
              </>
            )}
          </div>
        )}

        <div className="grid max-w-3xl gap-4 sm:grid-cols-[1fr_8rem]">
          <TextField
            id="snmp-target"
            label="Address"
            value={form.target}
            placeholder={device.address}
            hint="Leave empty to poll the address the device sends flows from."
            onChange={(target) => update({ target })}
          />
          <TextField
            id="snmp-port"
            label="Port"
            value={String(form.port || "")}
            inputMode="numeric"
            onChange={(port) => update({ port: Number(port.replace(/\D/g, "")) || 0 })}
          />
        </div>

        <FormError message={problem ?? errorText(save.error ?? remove.error)} />
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={busy}>
            Save
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={() => run(() => test.mutate())}
          >
            {test.isPending ? "Testing…" : "Test"}
          </Button>
          {saved.configured && (
            <Button type="button" variant="ghost" disabled={busy} onClick={() => remove.mutate()}>
              Remove SNMP settings
            </Button>
          )}
        </div>
        {save.isSuccess && !save.isPending && (
          <p className="text-sm text-muted-foreground" role="status">
            Saved.{form.enabled && device.status === "approved" ? " Polling now." : ""}
          </p>
        )}
      </form>

      {test.error && (
        <Alert variant="destructive">
          <CircleAlertIcon />
          <AlertTitle>The test failed</AlertTitle>
          <AlertDescription>{errorText(test.error)}</AlertDescription>
        </Alert>
      )}
      {test.data && !test.isPending && <TestResult interfaces={test.data} />}

      <SNMPScriptCommands guide={guideForDevice(device)} deviceId={device.id} form={form} />
    </div>
  );
}

function TestResult({ interfaces }: { interfaces: SNMPInterface[] }) {
  return (
    <div className="space-y-2">
      <Alert>
        <CircleCheckIcon />
        <AlertTitle>
          The device answered: {interfaces.length}{" "}
          {interfaces.length === 1 ? "interface" : "interfaces"}.
        </AlertTitle>
        <AlertDescription>Nothing was saved. Save the settings to poll regularly.</AlertDescription>
      </Alert>
      <Table aria-label="Interfaces found">
        <TableHeader>
          <TableRow>
            <TableHead className="w-16">ifIndex</TableHead>
            <TableHead>Name</TableHead>
            <TableHead>Description</TableHead>
            <TableHead className="text-right">Speed</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {interfaces.map((iface) => (
            <TableRow key={iface.ifindex}>
              <TableCell className="font-mono">{iface.ifindex}</TableCell>
              <TableCell>{iface.name}</TableCell>
              <TableCell className="whitespace-normal">{iface.description}</TableCell>
              <TableCell className="text-right tabular-nums">{formatSpeed(iface.speed)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

/** How long to wait after typing before asking for new commands. */
const TYPING_DELAY_MS = 400;

/**
 * Commands that let this server read the device over SNMP, filled in from
 * the form, for guides whose script writes them.
 */
function SNMPScriptCommands({
  guide,
  deviceId,
  form,
}: {
  guide: DeviceGuide;
  deviceId: number;
  form: SNMPForm;
}) {
  if (guide.kind !== "script" || !guide.snmpScript) {
    return null;
  }
  return <SNMPScriptCommandsFor guide={guide} deviceId={deviceId} form={form} />;
}

function SNMPScriptCommandsFor({
  guide,
  deviceId,
  form,
}: {
  guide: ScriptGuide;
  deviceId: number;
  form: SNMPForm;
}) {
  const text = guide.snmpScript;
  const server = useQuery(exporterSetupQueryOptions);
  const addresses = server.data?.addresses ?? [];
  const [picked, setPicked] = useState("");
  const address = picked || addresses[0]?.address || "";
  const request = useDebounced({ address, form }, TYPING_DELAY_MS);
  const commands = useQuery({
    queryKey: ["exporter-setup", "scripts", guide.script, "snmp", deviceId, request],
    queryFn: () => snmpScriptSetup(guide.script, request.address, request.form, deviceId),
    enabled: request.address !== "",
    staleTime: Number.POSITIVE_INFINITY,
    retry: false,
    gcTime: 0,
  });
  const items = addresses.map((a) => ({
    value: a.address,
    label: a.interface ? `${a.address} (${a.interface})` : a.address,
  }));

  return (
    <section className="space-y-4 border-t pt-5" aria-label={`${guide.label} SNMP commands`}>
      <div>
        <h3 className="font-medium">{guide.label} commands</h3>
        <p className="text-sm text-muted-foreground">
          Turn on read-only SNMP for this server's address only, with the settings above.
        </p>
      </div>
      {items.length > 1 && (
        <div className="grid max-w-sm gap-2">
          <Label htmlFor="snmp-server-address">Eddymeter address</Label>
          <Select items={items} value={address} onValueChange={(v) => v && setPicked(v)}>
            <SelectTrigger id="snmp-server-address" className="w-full font-mono">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {items.map((item) => (
                <SelectItem key={item.value} value={item.value} className="font-mono">
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}
      <FormError message={errorText(server.error ?? commands.error)} />
      {commands.data && (
        <div className="space-y-5">
          {commands.data.placeholders && (
            <p className="text-sm text-muted-foreground">
              Values you haven't typed above, such as a stored community or key, appear as{" "}
              <span className="font-mono">CHANGE-ME-…</span> placeholders. Replace them before
              pasting.
            </p>
          )}
          <CommandBlock
            title="SNMP setup commands"
            description={text?.setup && <GuideText text={text.setup} />}
            code={commands.data.setup}
          />
          {commands.data.restrict && (
            <CommandBlock
              title="Restrict the default community"
              description={text?.restrict && <GuideText text={text.restrict} />}
              code={commands.data.restrict}
            />
          )}
          <CommandBlock title="Check the SNMP configuration" code={commands.data.verify} />
          <CommandBlock
            title="Remove the SNMP community"
            description={text?.undo && <GuideText text={text.undo} />}
            code={commands.data.undo}
          />
        </div>
      )}
    </section>
  );
}

function Choice<T extends string>({
  id,
  label,
  value,
  items,
  onChange,
}: {
  id: string;
  label: string;
  value: T;
  items: { value: T; label: string }[];
  onChange: (value: T) => void;
}) {
  return (
    <div className="grid content-start gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Select items={items} value={value} onValueChange={(v) => v && onChange(v as T)}>
        <SelectTrigger id={id} className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {items.map((item) => (
            <SelectItem key={item.value} value={item.value}>
              {item.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  );
}

function TextField({
  id,
  label,
  value,
  hint,
  onChange,
  ...props
}: {
  id: string;
  label: string;
  value: string;
  hint?: string;
  onChange: (value: string) => void;
} & Omit<React.ComponentProps<typeof Input>, "onChange" | "value" | "id">) {
  return (
    <div className="grid content-start gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        value={value}
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => onChange(e.target.value)}
        {...props}
      />
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  );
}

/** A password field for a community or key; empty keeps the stored value. */
function Secret({
  id,
  label,
  value,
  isSet,
  keepHint,
  onChange,
}: {
  id: string;
  label: string;
  value: string;
  isSet: boolean;
  keepHint: string;
  onChange: (value: string) => void;
}) {
  return (
    <TextField
      id={id}
      label={label}
      type="password"
      autoComplete="new-password"
      value={value}
      placeholder={isSet ? "••••••••" : ""}
      hint={isSet ? keepHint : undefined}
      onChange={onChange}
    />
  );
}
