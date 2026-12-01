import { keepPreviousData, queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";
import type { Device } from "./devices";

/** An address of this server that exporters may send flows to. */
export interface ServerAddress {
  address: string;
  /** The network interface that has the address, such as "eth0". */
  interface: string;
}

/** This server's addresses and flow ports, from /api/exporter-setup. */
export interface ExporterSetup {
  /** Best guess first. */
  addresses: ServerAddress[];
  /** UDP ports the collector listens on; each accepts NetFlow v5, v9, IPFIX, and sFlow v5. */
  ports: number[];
  /** The ports among `ports` meant for sFlow, such as 6343; may be empty. */
  sflow_ports: number[];
  /** The NetFlow and IPFIX port to suggest, or 0 if the collector isn't listening. */
  suggested_port: number;
  /** Why configured ports are missing from `ports`, such as a port another program holds. */
  listen_problems: string[];
}

/** A device guide's commands, from /api/exporter-setup/scripts/{script}. */
export interface ScriptSetup {
  /** The script's ID, such as "mikrotik". */
  guide: string;
  address: string;
  port: number;
  /** Whether the collector listens on port. */
  listening: boolean;
  setup: string;
  undo: string;
  verify: string;
}

export const exporterSetupQueryOptions = queryOptions({
  queryKey: ["exporter-setup"],
  queryFn: ({ signal }) => apiFetch<ExporterSetup>("/api/exporter-setup", { signal }),
  staleTime: 60_000,
});

/** The commands of a script guide (see ScriptGuide.script) for an address and port. */
export function scriptSetupQueryOptions(script: string, address: string, port: number) {
  const params = new URLSearchParams({ address, port: String(port) });
  return queryOptions({
    queryKey: ["exporter-setup", "scripts", script, address, port],
    queryFn: ({ signal }) =>
      apiFetch<ScriptSetup>(`/api/exporter-setup/scripts/${encodeURIComponent(script)}?${params}`, {
        signal,
      }),
    staleTime: Number.POSITIVE_INFINITY,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

/** Sets a device's vendor hint; an empty hint clears it. */
export function setDeviceVendor(id: number, vendorHint: string): Promise<Device> {
  return apiFetch<Device>(`/api/devices/${id}/vendor`, {
    method: "PUT",
    body: { vendor_hint: vendorHint },
  });
}
