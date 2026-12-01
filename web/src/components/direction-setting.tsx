import { useMutation, useQueryClient } from "@tanstack/react-query";
import { LightbulbIcon } from "lucide-react";
import { errorText, FormError } from "@/components/form-error";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { type DeviceGuide, suggestsAddresses } from "@/lib/device-guides/registry";
import {
  type Device,
  type DirectionFrom,
  devicesQueryKey,
  setDeviceDirectionFrom,
} from "@/lib/devices";

const directionItems: { value: DirectionFrom; label: string }[] = [
  { value: "interfaces", label: "Interface roles" },
  { value: "addresses", label: "Addresses" },
];

const directionHelp: Record<DirectionFrom, string> = {
  interfaces:
    "Traffic from a LAN to a WAN interface is outbound, and from a WAN to a LAN interface inbound. " +
    "Use this when the device reports the interfaces each packet enters and leaves by.",
  addresses:
    "Traffic from an internal address to an external one is outbound, and the reverse inbound. " +
    "Internal addresses are private, link-local, multicast, and broadcast ones, and subnet labels " +
    "marked internal; traffic to or from the address the device exports from is router traffic. " +
    "Interfaces marked Ignore still leave their traffic out; other roles don't matter.",
};

/**
 * A device's traffic direction setting: whether direction comes from
 * interface roles or from addresses. guide is the guide for the device's
 * type, if it has one; when it recommends addresses and the device still
 * uses interface roles, the card suggests switching.
 */
export function DirectionSetting({
  device,
  guide,
  canManage,
}: {
  device: Device;
  guide: DeviceGuide | undefined;
  canManage: boolean;
}) {
  const queryClient = useQueryClient();
  const change = useMutation({
    mutationFn: (value: DirectionFrom) => setDeviceDirectionFrom(device.id, value),
    onSuccess: (updated) => {
      queryClient.setQueryData([...devicesQueryKey, device.id], updated);
      return queryClient.invalidateQueries({ queryKey: devicesQueryKey });
    },
  });
  const id = `device-${device.id}-direction`;
  const current = device.direction_from;

  return (
    <Card className="shadow-2xs">
      <CardHeader>
        <CardTitle>Traffic direction</CardTitle>
        <CardDescription className="max-w-4xl">
          How Eddymeter tells outbound, inbound, internal, and router traffic apart for this device.
          Changing it also changes reports of past traffic.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <FormError message={errorText(change.error)} />
        {guide && suggestsAddresses(guide, device) && (
          <Alert variant="info" role="status">
            <LightbulbIcon />
            <AlertTitle>Derive direction from addresses</AlertTitle>
            <AlertDescription>
              <p>
                {guide.label} doesn't report interfaces that tell outbound from inbound, so with
                interface roles its traffic lands in the wrong direction. Deriving direction from
                addresses fixes that.
              </p>
              {canManage ? (
                <Button
                  size="sm"
                  className="mt-2"
                  disabled={change.isPending}
                  onClick={() => change.mutate("addresses")}
                >
                  Use addresses
                </Button>
              ) : (
                <p>An admin can change it.</p>
              )}
            </AlertDescription>
          </Alert>
        )}
        <div className="grid max-w-md gap-2">
          <Label htmlFor={canManage ? id : undefined}>Direction from</Label>
          {canManage ? (
            <Select
              items={directionItems}
              value={current}
              disabled={change.isPending}
              onValueChange={(value) => value && value !== current && change.mutate(value)}
            >
              <SelectTrigger id={id} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {directionItems.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : (
            <p className="text-sm font-medium">
              {directionItems.find((item) => item.value === current)?.label ?? current}
            </p>
          )}
          <p className="text-xs text-muted-foreground">{directionHelp[current]}</p>
        </div>
      </CardContent>
    </Card>
  );
}
