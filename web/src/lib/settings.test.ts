import { describe, expect, it } from "vitest";
import {
  effectiveTimeZone,
  formatDateTime,
  formatListenAddrs,
  listTimeZones,
  parseListenAddrs,
  parseWholeNumber,
  type Settings,
} from "./settings";

function settingsWithZone(timeZone: string): Settings {
  return {
    organization: { name: "", time_zone: timeZone },
    retention: { flow_days: 30, hourly_days: 365 },
    collection: { listen_addrs: [":2055"], sflow_listen_addrs: [":6343"] },
    reference_data: {
      geo_source: "dbip-lite",
      maxmind_account_id: "",
      maxmind_license_key_set: false,
      ipinfo_token_set: false,
      ip2location_token_set: false,
    },
    export: { raw_row_cap: 1_000_000 },
    updates: { check: true },
    audit: { retention_days: 365 },
  };
}

describe("listen addresses", () => {
  it("parses one address per line or separated by commas, dropping repeats", () => {
    expect(parseListenAddrs(" 2055\n4739, 2055;\n\n192.0.2.1:9995 ")).toEqual([
      "2055",
      "4739",
      "192.0.2.1:9995",
    ]);
    expect(parseListenAddrs("  \n")).toEqual([]);
  });

  it("shows ports that listen on every address as plain numbers", () => {
    expect(formatListenAddrs([":2055", "192.0.2.1:4739", "[2001:db8::1]:4739"])).toBe(
      "2055\n192.0.2.1:4739\n[2001:db8::1]:4739",
    );
  });
});

describe("parseWholeNumber", () => {
  it("accepts whole numbers within bounds, with separators", () => {
    expect(parseWholeNumber(" 30 ", 1, 365)).toEqual({ value: 30 });
    expect(parseWholeNumber("1,000,000", 1, 100_000_000)).toEqual({ value: 1_000_000 });
  });

  it("rejects anything else with the allowed range", () => {
    for (const text of ["", "0", "366", "1.5", "30.0", "1e2", "0x1E", "ten", "-3"]) {
      expect(parseWholeNumber(text, 1, 365)).toEqual({
        error: "Enter a whole number from 1 to 365.",
      });
    }
  });
});

describe("time zones", () => {
  it("uses the organization's zone, or the browser's when none is set", () => {
    expect(effectiveTimeZone(settingsWithZone("Asia/Tokyo"))).toBe("Asia/Tokyo");
    const browser = Intl.DateTimeFormat().resolvedOptions().timeZone;
    expect(effectiveTimeZone(settingsWithZone(""))).toBe(browser);
    expect(effectiveTimeZone(undefined)).toBe(browser);
  });

  it("lists zones sorted, including UTC", () => {
    const zones = listTimeZones();
    expect(zones).toContain("UTC");
    expect(zones).toContain("America/Denver");
    expect([...zones].sort()).toEqual(zones);
  });

  it("formats times in the given zone", () => {
    const iso = "2026-11-15T12:00:00Z";
    expect(formatDateTime(iso, "UTC")).toContain("12:00");
    expect(formatDateTime(iso, "Asia/Tokyo")).toContain("9:00");
    expect(formatDateTime("not a date", "UTC")).toBe("not a date");
  });
});
