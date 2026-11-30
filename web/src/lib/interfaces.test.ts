import { describe, expect, it } from "vitest";
import { deviceInterface, suggestedWAN } from "@/test/interfaces";
import {
  formatShare,
  interfaceLabel,
  MAX_INTERFACE_NAME_LENGTH,
  roleAttention,
  roleState,
  summarizeRoles,
  summarizeRolesByDevice,
  unconfirmedMessage,
  validateInterfaceName,
} from "./interfaces";

describe("validateInterfaceName", () => {
  it("accepts an empty name, which removes the name", () => {
    expect(validateInterfaceName("  ")).toBeNull();
  });

  it("accepts normal names", () => {
    expect(validateInterfaceName(" ISP uplink ")).toBeNull();
    expect(validateInterfaceName("ether1")).toBeNull();
  });

  it("rejects names the filter language reserves", () => {
    expect(validateInterfaceName("Router")).toMatch(/reserved/);
    expect(validateInterfaceName("42")).toMatch(/digits/);
  });

  it("limits the length in characters", () => {
    expect(validateInterfaceName("é".repeat(MAX_INTERFACE_NAME_LENGTH))).toBeNull();
    expect(validateInterfaceName("x".repeat(MAX_INTERFACE_NAME_LENGTH + 1))).toMatch(/at most/);
  });
});

describe("roleState", () => {
  it("tells confirmed, suggested, and missing roles apart", () => {
    expect(roleState(deviceInterface())).toBe("unassigned");
    expect(roleState(suggestedWAN)).toBe("suggested");
    expect(roleState(deviceInterface({ role: "lan", role_source: "manual" }))).toBe("confirmed");
  });
});

describe("summarizeRoles", () => {
  const list = [
    suggestedWAN,
    deviceInterface({ ifindex: 2 }),
    deviceInterface({ ifindex: 3 }),
    deviceInterface({ ifindex: 4, role: "lan", role_source: "manual" }),
  ];

  it("counts interfaces by role state", () => {
    expect(summarizeRoles(list)).toEqual({ total: 4, confirmed: 1, suggested: 1, unassigned: 2 });
  });

  it("groups by device", () => {
    const byDevice = summarizeRolesByDevice([
      ...list,
      deviceInterface({ device_id: 2, role: "wan", role_source: "manual" }),
    ]);
    expect(byDevice.get(1)?.total).toBe(4);
    expect(byDevice.get(2)).toEqual({ total: 1, confirmed: 1, suggested: 0, unassigned: 0 });
  });

  it("describes what still needs an admin", () => {
    expect(unconfirmedMessage(summarizeRoles(list))).toBe(
      "2 interfaces have no role, and 1 suggested role is not confirmed.",
    );
    expect(unconfirmedMessage(summarizeRoles([suggestedWAN, suggestedWAN]))).toBe(
      "2 suggested roles are not confirmed.",
    );
    expect(
      unconfirmedMessage(summarizeRoles([deviceInterface({ role: "lan", role_source: "manual" })])),
    ).toBeNull();
  });
});

describe("roleAttention", () => {
  it("puts interfaces without a role first", () => {
    expect(roleAttention({ total: 4, confirmed: 0, suggested: 2, unassigned: 2 })).toEqual({
      severity: "missing",
      text: "2 without a role",
    });
    expect(roleAttention({ total: 4, confirmed: 3, suggested: 1, unassigned: 0 })).toEqual({
      severity: "unconfirmed",
      text: "1 to confirm",
    });
    expect(roleAttention({ total: 4, confirmed: 4, suggested: 0, unassigned: 0 })).toBeNull();
  });
});

describe("interfaceLabel", () => {
  it("falls back to the interface number", () => {
    expect(interfaceLabel(deviceInterface({ ifindex: 7 }))).toBe("Interface 7");
    expect(interfaceLabel(deviceInterface({ display_name: "bridge" }))).toBe("bridge");
  });
});

describe("formatShare", () => {
  it("rounds down to whole percentages", () => {
    expect(formatShare(0.4999)).toBe("49%");
    expect(formatShare(1)).toBe("100%");
    expect(formatShare(0.001)).toBe("<1%");
    expect(formatShare(0)).toBe("0%");
  });
});
