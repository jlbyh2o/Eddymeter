import { LightbulbIcon } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { guideForDetected, suggestsDetectedType } from "@/lib/device-guides/registry";
import type { Device } from "@/lib/devices";
import type { DetectedVendor as Detected } from "@/lib/snmp";

/**
 * What a device says about itself over SNMP. If its vendor has a device
 * guide and the device has no type yet, suggests setting the type to that
 * guide, in one click for admins. A device whose type is set keeps it: the
 * detected vendor is then shown for information only.
 */
export function DetectedVendor({
  device,
  detected,
  canManage,
  pending = false,
  onSetType,
}: {
  device: Pick<Device, "vendor_hint">;
  /** From the device's SNMP settings; null until a poll reads it. */
  detected: Detected | null;
  canManage: boolean;
  /** True while a type change is being saved. */
  pending?: boolean;
  /** Sets the device's type to the given vendor hint. */
  onSetType: (vendorHint: string) => void;
}) {
  if (!detected) {
    return null;
  }
  const guide = guideForDetected(detected);

  if (guide?.vendorHint && suggestsDetectedType(guide, device)) {
    const hint = guide.vendorHint;
    return (
      <Alert variant="info" role="status">
        <LightbulbIcon />
        <AlertTitle>This looks like {guide.label}</AlertTitle>
        <AlertDescription>
          <p>
            Over SNMP, the device identifies itself as {detected.vendor}. Set its type to see the{" "}
            {guide.label} guide.
          </p>
          {detected.sys_descr && (
            <p className="line-clamp-2 break-words text-xs" title={detected.sys_descr}>
              {detected.sys_descr}
            </p>
          )}
          {canManage ? (
            <Button size="sm" className="mt-2" disabled={pending} onClick={() => onSetType(hint)}>
              Set type to {guide.label}
            </Button>
          ) : (
            <p>An admin can set its type.</p>
          )}
        </AlertDescription>
      </Alert>
    );
  }

  return (
    <div className="space-y-0.5 text-sm" role="note" aria-label="Detected over SNMP">
      <p>
        <span className="text-muted-foreground">Detected over SNMP: </span>
        <span className="font-medium">
          {detected.vendor ||
            (detected.sys_object_id
              ? `unrecognized vendor (sysObjectID ${detected.sys_object_id})`
              : "unrecognized vendor")}
        </span>
      </p>
      {detected.sys_descr && (
        <p className="break-words text-xs text-muted-foreground">{detected.sys_descr}</p>
      )}
    </div>
  );
}
