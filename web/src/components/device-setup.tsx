import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FlowPortProblems, GenericExporterGuidance } from "@/components/add-device";
import { errorText, FormError } from "@/components/form-error";
import { MikroTikSetupHelper } from "@/components/mikrotik-setup-helper";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { type Device, devicesQueryKey } from "@/lib/devices";
import { isMikroTik, setDeviceVendor, VENDOR_MIKROTIK } from "@/lib/exporter-setup";

/**
 * A device's setup instructions: the MikroTik helper for a device marked as
 * MikroTik, and general guidance otherwise. Admins can mark or unmark a
 * device as MikroTik.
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
  const mikroTik = isMikroTik(device);

  return (
    <Card>
      <CardHeader>
        <CardTitle>{mikroTik ? "MikroTik RouterOS setup" : "Setup"}</CardTitle>
        <CardDescription>
          {mikroTik
            ? "Commands that send this router's Traffic Flow (IPFIX) to Flowalyzer."
            : "How to send this device's flows to Flowalyzer."}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <FormError message={errorText(vendor.error)} />
        {canManage && (
          <div className="flex flex-wrap items-center gap-3 text-sm">
            {mikroTik ? (
              <>
                <span className="text-muted-foreground">Marked as a MikroTik router.</span>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={vendor.isPending}
                  onClick={() => vendor.mutate("")}
                >
                  Not a MikroTik router
                </Button>
              </>
            ) : (
              <>
                <span className="text-muted-foreground">
                  Is this a MikroTik router? Mark it to see ready-to-paste RouterOS commands.
                </span>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={vendor.isPending}
                  onClick={() => vendor.mutate(VENDOR_MIKROTIK)}
                >
                  Mark as MikroTik
                </Button>
              </>
            )}
          </div>
        )}
        <FlowPortProblems />
        {mikroTik ? <MikroTikSetupHelper /> : <GenericExporterGuidance />}
      </CardContent>
    </Card>
  );
}
