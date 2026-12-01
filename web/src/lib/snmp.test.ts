import { describe, expect, it } from "vitest";
import { deviceInterface } from "@/test/interfaces";
import { summarizeRoles } from "./interfaces";
import { formatSpeed, formFromSettings, type SNMPSettings, validateSNMPForm } from "./snmp";

const unconfigured: SNMPSettings = {
  configured: false,
  enabled: false,
  version: "",
  port: 0,
  target: "",
  security_level: "",
  username: "",
  auth_protocol: "",
  priv_protocol: "",
  community_set: false,
  auth_key_set: false,
  priv_key_set: false,
  last_poll: null,
  last_success: null,
  last_error: "",
  interfaces: 0,
  next_poll: null,
  interval_seconds: 900,
  detected: null,
  updated_at: null,
};

const savedV3: SNMPSettings = {
  ...unconfigured,
  configured: true,
  enabled: true,
  version: "v3",
  port: 161,
  security_level: "authPriv",
  username: "eddymeter",
  auth_protocol: "SHA-512",
  priv_protocol: "AES-256",
  auth_key_set: true,
  priv_key_set: true,
};

describe("formFromSettings", () => {
  it("starts a new device with polling on, v2c, and strong v3 defaults", () => {
    expect(formFromSettings(unconfigured)).toEqual({
      enabled: true,
      version: "v2c",
      port: 161,
      target: "",
      community: "",
      security_level: "authPriv",
      username: "",
      auth_protocol: "SHA-256",
      auth_key: "",
      priv_protocol: "AES",
      priv_key: "",
    });
  });

  it("keeps saved settings but never secrets", () => {
    const form = formFromSettings(savedV3);
    expect(form).toMatchObject({
      version: "v3",
      auth_protocol: "SHA-512",
      priv_protocol: "AES-256",
    });
    expect(form.auth_key).toBe("");
    expect(form.priv_key).toBe("");
  });
});

describe("validateSNMPForm", () => {
  const v2c = { ...formFromSettings(unconfigured), community: "s3cret" };
  const v3 = {
    ...formFromSettings(unconfigured),
    version: "v3" as const,
    username: "eddymeter",
    auth_key: "auth-key-1",
    priv_key: "priv-key-1",
  };

  it("accepts complete settings", () => {
    expect(validateSNMPForm(v2c, unconfigured)).toBeNull();
    expect(validateSNMPForm(v3, unconfigured)).toBeNull();
    expect(
      validateSNMPForm({ ...v3, security_level: "noAuthNoPriv", auth_key: "" }, unconfigured),
    ).toBeNull();
  });

  it("asks for missing or short secrets unless stored ones are kept", () => {
    expect(validateSNMPForm({ ...v2c, community: "" }, unconfigured)).toMatch(/community/);
    expect(validateSNMPForm({ ...v3, username: " " }, unconfigured)).toMatch(/user name/);
    expect(validateSNMPForm({ ...v3, auth_key: "short" }, unconfigured)).toMatch(
      /authentication key/,
    );
    expect(validateSNMPForm({ ...v3, priv_key: "" }, unconfigured)).toMatch(/privacy key/);
    expect(validateSNMPForm({ ...v3, auth_key: "", priv_key: "" }, savedV3)).toBeNull();
    // Stored v3 keys don't count for v2c, nor for another user or address.
    expect(validateSNMPForm({ ...v2c, community: "" }, savedV3)).toMatch(/community/);
    const keep = { ...v3, auth_key: "", priv_key: "" };
    expect(validateSNMPForm({ ...keep, username: "other" }, savedV3)).toMatch(/authentication key/);
    expect(validateSNMPForm({ ...keep, target: "203.0.113.9" }, savedV3)).toMatch(
      /authentication key/,
    );
  });

  it("checks the port", () => {
    expect(validateSNMPForm({ ...v2c, port: 0 }, unconfigured)).toMatch(/port/);
    expect(validateSNMPForm({ ...v2c, port: 70000 }, unconfigured)).toMatch(/port/);
  });
});

describe("formatSpeed", () => {
  it("formats interface speeds", () => {
    expect(formatSpeed(0)).toBe("");
    expect(formatSpeed(10_000_000)).toBe("10 Mb/s");
    expect(formatSpeed(100_000_000)).toBe("100 Mb/s");
    expect(formatSpeed(1_000_000_000)).toBe("1 Gb/s");
    expect(formatSpeed(2_500_000_000)).toBe("2.5 Gb/s");
    expect(formatSpeed(10_000_000_000)).toBe("10 Gb/s");
    expect(formatSpeed(64_000)).toBe("64 kb/s");
  });
});

describe("summarizeRoles", () => {
  it("doesn't count interfaces without traffic toward roles to confirm", () => {
    const summary = summarizeRoles([
      deviceInterface({ ifindex: 1 }),
      deviceInterface({ ifindex: 2, flows: 0, last_seen: null, first_seen: null }),
    ]);
    expect(summary).toEqual({ total: 2, confirmed: 0, suggested: 0, unassigned: 1 });
  });
});
