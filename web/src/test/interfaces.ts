import type { DeviceInterface } from "@/lib/interfaces";

/** Returns an interface for tests, with the given fields changed. */
export function deviceInterface(overrides: Partial<DeviceInterface> = {}): DeviceInterface {
  return {
    device_id: 1,
    ifindex: 1,
    name: "",
    display_name: "",
    snmp_name: "",
    snmp_description: "",
    snmp_speed: 0,
    role: null,
    role_source: null,
    suggestion: null,
    flows: 1200,
    bytes: 5_000_000,
    public_share: null,
    traffic_share: 0.5,
    first_seen: "2026-06-01T12:00:00Z",
    last_seen: "2026-06-01T12:05:00Z",
    updated_at: "2026-06-01T12:00:00Z",
    ...overrides,
  };
}

/** A WAN interface with an unconfirmed suggestion based on its traffic. */
export const suggestedWAN = deviceInterface({
  ifindex: 1,
  role: "wan",
  role_source: "suggested",
  suggestion: {
    role: "wan",
    reason: "92% of IPv4 traffic on this interface is to or from public addresses",
  },
  public_share: 0.92,
});
