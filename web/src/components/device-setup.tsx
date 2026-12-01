import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FlowPortProblems } from "@/components/add-device";
import { DeviceGuideView } from "@/components/device-guide";
import { DeviceTypePicker } from "@/components/device-type-picker";
import { errorText, FormError } from "@/components/form-error";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  deviceGuides,
  findGuide,
  guideForDevice,
  guideForVendorHint,
} from "@/lib/device-guides/registry";
import { type Device, devicesQueryKey } from "@/lib/devices";
import { setDeviceVendor } from "@/lib/exporter-setup";

/** The picker's value for a device whose type isn't one with a guide. */
const OTHER = "other";

/** Guides for a specific device type, which a device can be marked with. */
const typedGuides = deviceGuides.filter((g) => g.vendorHint);

/**
 * A device's setup instructions: the guide for the device's type, or the
 * generic guide for the protocol it exports. Admins can set the device's
 * type, which is stored as its vendor hint.
 */
export function DeviceSetup({ device, canManage }: { device: Device; canManage: boolean }) {
  const queryClient = useQueryClient();
  const vendor = useMutation({
    mutationFn: (hint: string) => setDeviceVendor(device.id, hint),
    onSuccess: (updated) => {
      queryClient.setQueryData([...devicesQueryKey, device.id], updated);
      return queryClient.invalidateQueries({ queryKey: devicesQueryKey });
    },
  });
  const typed = guideForVendorHint(device.vendor_hint);
  const guide = guideForDevice(device);

  return (
    <Card>
      <CardHeader>
        <CardTitle>{typed ? `${typed.label} setup` : "Setup"}</CardTitle>
        <CardDescription>How to send this device's flows to Eddymeter.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <FormError message={errorText(vendor.error)} />
        {canManage && (
          <div className="space-y-1.5">
            <DeviceTypePicker
              id={`device-${device.id}-type`}
              value={typed?.id ?? OTHER}
              guides={typedGuides}
              extraItems={[{ value: OTHER, label: "Other or unknown" }]}
              disabled={vendor.isPending}
              onChange={(id) => {
                const hint = findGuide(id)?.vendorHint ?? "";
                if (hint !== device.vendor_hint) {
                  vendor.mutate(hint);
                }
              }}
            />
            <p className="text-xs text-muted-foreground">
              Set the device's type to see its own guide. Other devices get general guidance for the
              protocol they export.
            </p>
          </div>
        )}
        <FlowPortProblems />
        <DeviceGuideView guide={guide} />
      </CardContent>
    </Card>
  );
}
