import { useQuery } from "@tanstack/react-query";
import { CircleAlertIcon } from "lucide-react";
import { useState } from "react";
import { DeviceGuideView } from "@/components/device-guide";
import { DeviceTypePicker } from "@/components/device-type-picker";
import { errorText, FormError } from "@/components/form-error";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { findGuide } from "@/lib/device-guides/registry";
import { exporterSetupQueryOptions } from "@/lib/exporter-setup";

/**
 * General instructions for exporters Eddymeter has no helper for: where to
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
  const { addresses, ports, sflow_ports: sflowPorts } = server.data;
  // Every port accepts every protocol; name each protocol's own ports when
  // there are any.
  const netflowPorts = ports.filter((p) => !sflowPorts.includes(p));
  const shownNetflowPorts = netflowPorts.length > 0 ? netflowPorts : ports;
  const shownSFlowPorts = sflowPorts.length > 0 ? sflowPorts : ports;
  return (
    <div className="space-y-3 text-sm">
      <p>
        Configure the device to export <strong>IPFIX</strong> (or NetFlow v9 or v5), or{" "}
        <strong>sFlow</strong> for switches, over UDP to the address it reaches this server on:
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
        <dd className="font-mono">
          {shownNetflowPorts.length > 0 ? shownNetflowPorts.join(" or ") : "—"}
        </dd>
        <dt className="text-muted-foreground">sFlow port</dt>
        <dd className="font-mono">
          {shownSFlowPorts.length > 0 ? shownSFlowPorts.join(" or ") : "—"}
        </dd>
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
          For sFlow, sample ingress traffic on the ports you want to see, about 1 in 1,000 packets
          on 1 Gb/s ports and 1 in 10,000 on 10 Gb/s ports (more often on quiet networks, such as 1
          in 256). Eddymeter scales the samples by the sampling rate.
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

/**
 * Says which configured flow ports aren't open, and why, so nobody points a
 * device at one. The setup instructions offer only the open ports.
 */
export function FlowPortProblems() {
  const server = useQuery(exporterSetupQueryOptions);
  const problems = server.data?.listen_problems ?? [];
  if (problems.length === 0) {
    return null;
  }
  return (
    <Alert variant="destructive">
      <CircleAlertIcon />
      <AlertDescription>
        <p>Some flow ports could not be opened, so they aren't offered below:</p>
        <ul className="list-disc pl-4">
          {problems.map((problem) => (
            <li key={problem}>{problem}</li>
          ))}
        </ul>
        <p>An admin can change them under Flow collection in Settings.</p>
      </AlertDescription>
    </Alert>
  );
}

/**
 * Setup instructions for a new device: a device-type picker and the guide
 * for the type picked.
 */
export function AddDevicePanel() {
  const [guideId, setGuideId] = useState<string | null>(null);
  const guide = guideId ? findGuide(guideId) : undefined;
  return (
    <div className="min-w-0 space-y-4">
      <FlowPortProblems />
      <div className="space-y-1.5">
        <DeviceTypePicker id="add-device-type" value={guideId} onChange={setGuideId} />
        {!guide && (
          <p className="text-xs text-muted-foreground">
            Not listed? Choose a generic NetFlow, IPFIX, or sFlow guide at the end of the list.
          </p>
        )}
      </div>
      {guide && <DeviceGuideView guide={guide} />}
    </div>
  );
}
