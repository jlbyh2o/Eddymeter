import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { errorText, FormError } from "@/components/form-error";
import { MikroTikSetupHelper } from "@/components/mikrotik-setup-helper";
import { Button } from "@/components/ui/button";
import { exporterSetupQueryOptions } from "@/lib/exporter-setup";

/**
 * General instructions for exporters Flowalyzer has no helper for: where to
 * send flows and which settings work well.
 */
export function GenericExporterGuidance() {
  const server = useQuery(exporterSetupQueryOptions);
  if (server.error) {
    return <FormError message={errorText(server.error)} />;
  }
  if (!server.data) {
    return <p className="text-sm text-muted-foreground">Loading this server's addresses…</p>;
  }
  const { addresses, ports } = server.data;
  return (
    <div className="space-y-3 text-sm">
      <p>
        Configure the device to export <strong>IPFIX</strong> (or NetFlow v9 or v5) over UDP to the
        address it reaches this server on:
      </p>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
        <dt className="text-muted-foreground">Address</dt>
        <dd>
          {addresses.length > 0 ? (
            <ul>
              {addresses.map((a, i) => (
                <li key={a.address}>
                  <span className="font-mono">{a.address}</span>
                  <span className="text-muted-foreground">
                    {" "}
                    ({a.interface}){i === 0 && addresses.length > 1 && ", most likely"}
                  </span>
                </li>
              ))}
            </ul>
          ) : (
            "this server's IP address"
          )}
        </dd>
        <dt className="text-muted-foreground">UDP port</dt>
        <dd className="font-mono">{ports.length > 0 ? ports.join(" or ") : "—"}</dd>
      </dl>
      <ul className="list-disc space-y-1 pl-5 text-muted-foreground">
        <li>
          Set the active flow timeout to about 1 minute so long connections are reported promptly,
          and the inactive timeout to about 15 seconds.
        </li>
        <li>
          Export from the device's routed interfaces. If the device reports each interface
          separately, enable export in one direction only (ingress), so traffic isn't counted twice.
        </li>
        <li>
          Point the device at one address and port only; sending the same flows twice doubles the
          totals.
        </li>
      </ul>
      <p className="text-muted-foreground">
        The device appears on the Devices page once its first flows arrive.
      </p>
    </div>
  );
}

type Vendor = "mikrotik" | "other";

const vendors: { value: Vendor; label: string }[] = [
  { value: "mikrotik", label: "MikroTik RouterOS" },
  { value: "other", label: "Other devices" },
];

/** Setup instructions for a new device: the MikroTik helper or general guidance. */
export function AddDevicePanel() {
  const [vendor, setVendor] = useState<Vendor>("mikrotik");
  return (
    <div className="space-y-4">
      <fieldset className="flex flex-wrap gap-2">
        <legend className="sr-only">Device type</legend>
        {vendors.map((v) => (
          <Button
            key={v.value}
            type="button"
            size="sm"
            variant={vendor === v.value ? "default" : "outline"}
            aria-pressed={vendor === v.value}
            onClick={() => setVendor(v.value)}
          >
            {v.label}
          </Button>
        ))}
      </fieldset>
      {vendor === "mikrotik" ? <MikroTikSetupHelper /> : <GenericExporterGuidance />}
    </div>
  );
}
