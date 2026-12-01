import type { Device } from "@/lib/devices";

/** Returns a device for tests, with the given fields changed. */
export function device(overrides: Partial<Device> = {}): Device {
  return {
    id: 1,
    address: "192.0.2.1",
    name: "",
    status: "pending",
    vendor_hint: "",
    direction_from: "interfaces",
    protocol: "IPFIX",
    first_seen: "2026-06-01T12:00:00Z",
    last_seen: "2026-06-01T12:05:00Z",
    packet_rate: 2.5,
    flow_rate: 40,
    live: null,
    created_at: "2026-06-01T12:00:00Z",
    updated_at: "2026-06-01T12:00:00Z",
    ...overrides,
  };
}
