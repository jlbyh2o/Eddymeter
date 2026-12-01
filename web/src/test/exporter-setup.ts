import { vi } from "vitest";
import type { ExporterSetup, MikroTikSetup } from "@/lib/exporter-setup";

export const serverSetup: ExporterSetup = {
  addresses: [
    { address: "192.0.2.10", interface: "eth0" },
    { address: "2001:db8::10", interface: "eth0" },
  ],
  ports: [2055, 4739, 6343],
  sflow_ports: [6343],
  suggested_port: 2055,
  listen_problems: [],
};

/** Returns what the server would send for a MikroTik helper request. */
export function mikroTikSetup(address: string, port: number): MikroTikSetup {
  return {
    address,
    port,
    listening: true,
    active_flow_timeout: "1m",
    inactive_flow_timeout: "15s",
    setup: `/ip traffic-flow target add dst-address=${address} port=${port} version=ipfix\n`,
    undo: `/ip traffic-flow target remove [find dst-address=${address}]\n`,
    verify: "/ip traffic-flow print\n",
  };
}

/**
 * A fetch mock that answers the exporter setup API like the server, and
 * passes other requests to other.
 */
export function exporterSetupFetch(
  other: (path: string, init?: RequestInit) => Promise<Response> = async () =>
    Response.json({ error: "not found" }, { status: 404 }),
) {
  return vi.fn(async (path: string, init?: RequestInit) => {
    const url = new URL(path, "https://flowalyzer.test");
    if (url.pathname === "/api/exporter-setup") {
      return Response.json(serverSetup);
    }
    if (url.pathname === "/api/exporter-setup/mikrotik") {
      const address = url.searchParams.get("address") ?? "";
      if (address === "127.0.0.1") {
        return Response.json(
          { error: "a loopback address can't be reached from other devices" },
          { status: 400 },
        );
      }
      return Response.json(mikroTikSetup(address, Number(url.searchParams.get("port"))));
    }
    return other(path, init);
  });
}
