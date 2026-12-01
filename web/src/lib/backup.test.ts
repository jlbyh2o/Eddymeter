import { describe, expect, it } from "vitest";
import { count, filenameFrom, passphraseProblem } from "./backup";

describe("passphraseProblem", () => {
  it("requires 12 characters and a matching confirmation", () => {
    expect(passphraseProblem("short", "short")).toMatch(/at least 12/);
    // Characters, not bytes or UTF-16 units.
    expect(passphraseProblem("🔑".repeat(11), "🔑".repeat(11))).toMatch(/at least 12/);
    expect(passphraseProblem("🔑".repeat(12), "🔑".repeat(12))).toBeNull();
    expect(passphraseProblem("a long passphrase", "a long passphrase.")).toMatch(/don't match/);
  });
});

describe("filenameFrom", () => {
  it("reads the file name from Content-Disposition", () => {
    expect(filenameFrom('attachment; filename="flowalyzer-backup-2026-06-01.json"')).toBe(
      "flowalyzer-backup-2026-06-01.json",
    );
    expect(filenameFrom(null)).toBe("flowalyzer-backup.json");
  });
});

describe("count", () => {
  it("picks the singular or plural", () => {
    expect(count(1, "device", "devices")).toBe("1 device");
    expect(count(1200, "device", "devices")).toBe("1,200 devices");
  });
});
