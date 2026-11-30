import { describe, expect, it } from "vitest";
import { isMikroTik } from "./exporter-setup";

describe("isMikroTik", () => {
  it("matches the MikroTik vendor hint regardless of case", () => {
    expect(isMikroTik({ vendor_hint: "MikroTik" })).toBe(true);
    expect(isMikroTik({ vendor_hint: "mikrotik" })).toBe(true);
    expect(isMikroTik({ vendor_hint: "" })).toBe(false);
    expect(isMikroTik({ vendor_hint: "Juniper" })).toBe(false);
  });
});
