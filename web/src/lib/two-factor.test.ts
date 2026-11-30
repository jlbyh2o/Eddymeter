import { describe, expect, it } from "vitest";
import { needsSecondFactor } from "./auth";
import { groupSecret, isCompleteCode } from "./two-factor";

describe("groupSecret", () => {
  it("splits the key into groups of four", () => {
    expect(groupSecret("ABCDEFGHIJKLMNOP")).toBe("ABCD EFGH IJKL MNOP");
    expect(groupSecret("ABCDEF")).toBe("ABCD EF");
  });
});

describe("isCompleteCode", () => {
  it("accepts six digits with optional spaces", () => {
    expect(isCompleteCode("123456")).toBe(true);
    expect(isCompleteCode("123 456")).toBe(true);
    expect(isCompleteCode("12345")).toBe(false);
    expect(isCompleteCode("12345a")).toBe(false);
  });
});

describe("needsSecondFactor", () => {
  it("tells a code request from a signed-in user", () => {
    expect(needsSecondFactor({ two_factor_required: true })).toBe(true);
    expect(
      needsSecondFactor({
        id: 1,
        username: "a",
        display_name: "",
        role: "admin",
        created_at: "",
        last_login_at: null,
        two_factor_enabled: false,
        two_factor_enrollment_required: false,
      }),
    ).toBe(false);
  });
});
