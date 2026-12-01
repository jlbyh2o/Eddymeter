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

/** RouterOS commands from /api/exporter-setup/mikrotik. */
export interface MikroTikSetup {
  address: string;
  port: number;
  /** Whether the collector listens on port. */
  listening: boolean;
  active_flow_timeout: string;
  inactive_flow_timeout: string;
  setup: string;
  undo: string;
  verify: string;
}

export const exporterSetupQueryOptions = queryOptions({
  queryKey: ["exporter-setup"],
  queryFn: ({ signal }) => apiFetch<ExporterSetup>("/api/exporter-setup", { signal }),
  staleTime: 60_000,
});

export function mikroTikSetupQueryOptions(address: string, port: number) {
  const params = new URLSearchParams({ address, port: String(port) });
  return queryOptions({
    queryKey: ["exporter-setup", "mikrotik", address, port],
    queryFn: ({ signal }) =>
      apiFetch<MikroTikSetup>(`/api/exporter-setup/mikrotik?${params}`, { signal }),
    staleTime: Number.POSITIVE_INFINITY,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

/** The vendor hint of MikroTik RouterOS devices (internal/devices). */
export const VENDOR_MIKROTIK = "MikroTik";

/** Reports whether a device is marked as a MikroTik router. */
export function isMikroTik(device: Pick<Device, "vendor_hint">): boolean {
  return device.vendor_hint.toLowerCase() === VENDOR_MIKROTIK.toLowerCase();
}

/** Sets a device's vendor hint; an empty hint clears it. */
export function setDeviceVendor(id: number, vendorHint: string): Promise<Device> {
  return apiFetch<Device>(`/api/devices/${id}/vendor`, {
    method: "PUT",
    body: { vendor_hint: vendorHint },
  });
}
