import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { cn } from "cn";
import { CheckIcon, TriangleAlertIcon } from "lucide-react";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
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
import { formatAgo } from "@/lib/devices";
import {
  acceptRoleSuggestions,
  clearInterfaceRole,
  type DeviceInterface,
  deviceInterfacesQueryKey,
  deviceInterfacesQueryOptions,
  formatShare,
  type InterfaceRole,
  interfaceLabel,
  interfacesQueryKey,
  renameInterface,
  roleLabels,
  roleState,
  setInterfaceRole,
  summarizeRoles,
  unconfirmedMessage,
  validateInterfaceName,
} from "@/lib/interfaces";
import { formatDateTime, useTimeZone } from "@/lib/settings";

/**
 * Lists a device's interfaces and lets admins name them and set their
 * roles: suggested roles can be accepted one by one or all at once. Used on
 * the device page and in the setup wizard.
 *
 * With `warn`, a banner says when any interface lacks a confirmed role;
 * pass it for approved devices, whose traffic is being counted.
 */
export function InterfaceRoles({
  deviceId,
  canManage,
  warn = true,
}: {
  deviceId: number;
  canManage: boolean;
  warn?: boolean;
}) {
  const queryClient = useQueryClient();
  const timeZone = useTimeZone();
  const query = useQuery(deviceInterfacesQueryOptions(deviceId));
  const interfaces = query.data ?? [];
  const summary = summarizeRoles(interfaces);

  const replace = (updated: DeviceInterface) => {
    queryClient.setQueryData(deviceInterfacesQueryKey(deviceId), (old: DeviceInterface[] = []) =>
      old.map((iface) => (iface.ifindex === updated.ifindex ? updated : iface)),
    );
    return queryClient.invalidateQueries({ queryKey: interfacesQueryKey });
  };
  const roleChange = useMutation({
    mutationFn: ({ ifindex, role }: { ifindex: number; role: InterfaceRole | null }) =>
      role === null
        ? clearInterfaceRole(deviceId, ifindex)
        : setInterfaceRole(deviceId, ifindex, role),
    onSuccess: replace,
  });
  const acceptAll = useMutation({
    mutationFn: () => acceptRoleSuggestions(deviceId),
    onSuccess: (result) => {
      queryClient.setQueryData(deviceInterfacesQueryKey(deviceId), result.interfaces);
      return queryClient.invalidateQueries({ queryKey: interfacesQueryKey });
    },
  });

  if (query.isPending) {
    return <p className="text-sm text-muted-foreground">Loading interfaces…</p>;
  }
  if (query.error) {
    return <FormError message={errorText(query.error)} />;
  }
  if (interfaces.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        No interfaces yet. Interfaces appear here within a minute after the device's flows start
        arriving.
      </p>
    );
  }

  const message = unconfirmedMessage(summary);
  return (
    <div className="space-y-3">
      {warn && message && (
        <Alert className="border-amber-500/50 text-amber-700 dark:text-amber-400">
          <TriangleAlertIcon />
          <AlertTitle>Totals may be wrong until every interface has a role.</AlertTitle>
          <AlertDescription>
            {message}{" "}
            {canManage
              ? "Accept the suggestions or choose roles below."
              : "An admin needs to confirm them."}
          </AlertDescription>
        </Alert>
      )}
      {canManage && summary.suggested > 0 && (
        <div className="flex justify-end">
          <Button
            variant="outline"
            size="sm"
            disabled={acceptAll.isPending}
            onClick={() => acceptAll.mutate()}
          >
            <CheckIcon />
            Accept all suggestions
          </Button>
        </div>
      )}
      <FormError message={errorText(roleChange.error ?? acceptAll.error)} />
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-16">ifIndex</TableHead>
            <TableHead>Name</TableHead>
            <TableHead className="w-36">Role</TableHead>
            <TableHead>Status</TableHead>
            <TableHead className="text-right">Traffic</TableHead>
            <TableHead>Last seen</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {interfaces.map((iface) => {
            const state = roleState(iface);
            return (
              <TableRow
                key={iface.ifindex}
                className={cn(
                  state === "unassigned" && "bg-destructive/5",
                  state === "suggested" && "bg-amber-500/5",
                )}
              >
                <TableCell className="font-mono">{iface.ifindex}</TableCell>
                <TableCell>
                  {canManage ? (
                    <InterfaceNameInput
                      key={iface.name}
                      iface={iface}
                      onSaved={(updated) => void replace(updated)}
                    />
                  ) : (
                    iface.display_name || <span className="text-muted-foreground">—</span>
                  )}
                </TableCell>
                <TableCell>
                  {canManage ? (
                    <InterfaceRoleSelect
                      iface={iface}
                      disabled={roleChange.isPending}
                      onChange={(role) => roleChange.mutate({ ifindex: iface.ifindex, role })}
                    />
                  ) : iface.role ? (
                    roleLabels[iface.role]
                  ) : (
                    <span className="text-muted-foreground">Unassigned</span>
                  )}
                </TableCell>
                <TableCell className="min-w-56 whitespace-normal">
                  <RoleStatus
                    iface={iface}
                    canManage={canManage}
                    disabled={roleChange.isPending}
                    onAccept={(role) => roleChange.mutate({ ifindex: iface.ifindex, role })}
                  />
                </TableCell>
                <TableCell
                  className="text-right tabular-nums"
                  title={`${iface.flows.toLocaleString()} flows`}
                >
                  {formatShare(iface.traffic_share)}
                </TableCell>
                <TableCell
                  className="text-muted-foreground"
                  title={formatDateTime(iface.last_seen, timeZone)}
                >
                  {formatAgo(iface.last_seen)}
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </div>
  );
}

/** Shows whether a role is confirmed, suggested (with the reason), or missing. */
function RoleStatus({
  iface,
  canManage,
  disabled,
  onAccept,
}: {
  iface: DeviceInterface;
  canManage: boolean;
  disabled: boolean;
  onAccept: (role: InterfaceRole) => void;
}) {
  const state = roleState(iface);
  if (state === "confirmed") {
    return <span className="text-sm text-muted-foreground">Confirmed</span>;
  }
  if (state === "unassigned" || !iface.suggestion) {
    return (
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant="destructive">No role</Badge>
        {!iface.suggestion && (
          <span className="text-sm text-muted-foreground">
            {iface.public_share == null
              ? "No suggestion yet: too little IPv4 traffic to tell."
              : "No suggestion: traffic is a mix of public and private addresses."}
          </span>
        )}
      </div>
    );
  }
  const { role, reason } = iface.suggestion;
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Badge variant="outline" className="border-amber-500/60 text-amber-700 dark:text-amber-400">
        Suggested
      </Badge>
      <span className="text-sm text-muted-foreground">
        {roleLabels[role]} ({reason})
      </span>
      {canManage && (
        <Button
          variant="outline"
          size="xs"
          disabled={disabled}
          onClick={() => onAccept(role)}
          aria-label={`Accept ${roleLabels[role]} for ${interfaceLabel(iface)}`}
        >
          Accept
        </Button>
      )}
    </div>
  );
}

const CLEAR = "clear";

/** A role picker for one interface. It can also clear a role an admin set. */
export function InterfaceRoleSelect({
  iface,
  disabled,
  onChange,
}: {
  iface: DeviceInterface;
  disabled?: boolean;
  onChange: (role: InterfaceRole | null) => void;
}) {
  const items: { value: string; label: string }[] = (
    Object.keys(roleLabels) as InterfaceRole[]
  ).map((value) => ({ value, label: roleLabels[value] }));
  if (iface.role_source === "manual") {
    items.push({
      value: CLEAR,
      label: iface.suggestion
        ? `Use suggestion (${roleLabels[iface.suggestion.role]})`
        : "Clear role",
    });
  }
  return (
    <Select<string | null>
      items={items}
      value={iface.role}
      disabled={disabled}
      onValueChange={(value) => {
        if (value === CLEAR) {
          onChange(null);
        } else if (value) {
          onChange(value as InterfaceRole);
        }
      }}
    >
      <SelectTrigger size="sm" className="w-32" aria-label={`Role of ${interfaceLabel(iface)}`}>
        <SelectValue placeholder="Choose…" />
      </SelectTrigger>
      <SelectContent>
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/**
 * An inline name editor. It saves when the field loses focus or on Enter,
 * and Escape restores the saved name.
 */
function InterfaceNameInput({
  iface,
  onSaved,
}: {
  iface: DeviceInterface;
  onSaved: (iface: DeviceInterface) => void;
}) {
  const [value, setValue] = useState(iface.name);
  const [problem, setProblem] = useState<string | null>(null);
  const rename = useMutation({
    mutationFn: (name: string) => renameInterface(iface.device_id, iface.ifindex, name),
    onSuccess: (updated) => {
      setProblem(null);
      onSaved(updated);
    },
    onError: (error) => setProblem(errorText(error)),
  });

  const save = () => {
    if (value.trim() === iface.name || rename.isPending) {
      return;
    }
    const invalid = validateInterfaceName(value);
    if (invalid) {
      setProblem(invalid);
      return;
    }
    rename.mutate(value.trim());
  };

  return (
    <div className="grid gap-1">
      <Input
        value={value}
        placeholder={iface.display_name || "Add a name"}
        aria-label={`Name of interface ${iface.ifindex}`}
        aria-invalid={problem ? true : undefined}
        className="h-7 w-40"
        onChange={(e) => {
          setValue(e.target.value);
          setProblem(null);
        }}
        onBlur={save}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            save();
          } else if (e.key === "Escape") {
            setValue(iface.name);
            setProblem(null);
          }
        }}
      />
      {problem && (
        <p role="alert" className="text-xs text-destructive">
          {problem}
        </p>
      )}
    </div>
  );
}
