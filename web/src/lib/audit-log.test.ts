import { describe, expect, it } from "vitest";
import { type AuditEntry, auditLogPath, auditTarget, noAuditFilters } from "./audit-log";

const now = new Date("2026-11-30T12:00:00Z");

function params(path: string): Record<string, string> {
  const url = new URL(path, "https://flowalyzer.test");
  expect(url.pathname).toBe("/api/audit-log");
  return Object.fromEntries(url.searchParams);
}

describe("auditLogPath", () => {
  it("asks for the newest page without filters", () => {
    expect(params(auditLogPath(noAuditFilters, "", now))).toEqual({ limit: "50" });
  });

  it("sends the filters, a time range relative to now, and the cursor", () => {
    const path = auditLogPath({ actor: " alice ", action: "device.", range: "24h" }, "123_4", now);
    expect(params(path)).toEqual({
      actor: "alice",
      action: "device.",
      since: "2026-11-29T12:00:00.000Z",
      cursor: "123_4",
      limit: "50",
    });
  });
});

describe("auditTarget", () => {
  const base = { target_type: "subnet_label", target_id: "7" } as AuditEntry;

  it("names the target", () => {
    expect(auditTarget(base)).toBe("subnet label 7");
    expect(auditTarget({ ...base, target_id: "" })).toBe("subnet label");
    expect(auditTarget({ ...base, target_type: "" })).toBe("");
  });
});
