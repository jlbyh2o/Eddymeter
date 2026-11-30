import { describe, expect, it } from "vitest";
import { device } from "@/test/devices";
import {
  deviceLabel,
  formatAgo,
  formatRate,
  MAX_DEVICE_NAME_LENGTH,
  partitionDevices,
  validateDeviceName,
} from "./devices";

describe("validateDeviceName", () => {
  it("requires a name", () => {
    expect(validateDeviceName("   ")).toBe("Enter a name for the device.");
  });

  it("limits the length in characters", () => {
    expect(validateDeviceName("é".repeat(MAX_DEVICE_NAME_LENGTH))).toBeNull();
    expect(validateDeviceName("x".repeat(MAX_DEVICE_NAME_LENGTH + 1))).toMatch(/at most/);
  });

  it("accepts a normal name", () => {
    expect(validateDeviceName(" Main router ")).toBeNull();
  });
});

describe("partitionDevices", () => {
  it("separates pending devices, newest first, from the rest sorted by name", () => {
    const { pending, others } = partitionDevices([
      device({ id: 1, status: "approved", name: "Zeta" }),
      device({ id: 2, status: "pending", first_seen: "2026-06-01T10:00:00Z" }),
      device({ id: 3, status: "ignored", name: "Alpha" }),
      device({ id: 4, status: "pending", first_seen: "2026-06-01T11:00:00Z" }),
    ]);
    expect(pending.map((d) => d.id)).toEqual([4, 2]);
    expect(others.map((d) => d.id)).toEqual([3, 1]);
  });
});

describe("deviceLabel", () => {
  it("falls back to the address", () => {
    expect(deviceLabel(device())).toBe("192.0.2.1");
    expect(deviceLabel(device({ name: "Edge" }))).toBe("Edge");
  });
});

describe("formatRate", () => {
  it("formats rates", () => {
    expect(formatRate(0)).toBe("0/s");
    expect(formatRate(-1)).toBe("0/s");
    expect(formatRate(Number.NaN)).toBe("0/s");
    expect(formatRate(0.01)).toBe("<0.1/s");
    expect(formatRate(2.46)).toBe("2.5/s");
    expect(formatRate(12.6)).toBe("13/s");
  });
});

describe("formatAgo", () => {
  const now = new Date("2026-06-01T12:00:00Z");
  it("formats recent and older times", () => {
    expect(formatAgo("2026-06-01T11:59:30Z", now)).toBe("just now");
    expect(formatAgo("2026-06-01T11:55:00Z", now)).toMatch(/5 minutes ago/);
    expect(formatAgo("2026-06-01T09:00:00Z", now)).toMatch(/3 hours ago/);
    expect(formatAgo("2026-05-29T12:00:00Z", now)).toMatch(/3 days ago/);
  });
});
