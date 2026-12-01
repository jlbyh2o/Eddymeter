import { describe, expect, it } from "vitest";
import { byteLength, expiryWarning, type TLSCertificateInfo } from "./tls-certificate";

const base: TLSCertificateInfo = {
  subject: "CN=a",
  issuer: "CN=a",
  dns_names: [],
  ip_addresses: [],
  not_before: "2026-01-01T00:00:00Z",
  not_after: "2027-01-01T00:00:00Z",
  fingerprint_sha256: "",
  chain_length: 1,
  self_signed: false,
  expires_soon: false,
  expired: false,
};

describe("expiryWarning", () => {
  it("warns about expiring and expired certificates", () => {
    expect(expiryWarning(base)).toBeNull();
    expect(expiryWarning({ ...base, expires_soon: true })).toMatch(/expires soon/);
    expect(expiryWarning({ ...base, expires_soon: true, expired: true })).toMatch(/has expired/);
  });

  it("leaves self-signed renewal to the server until it fails", () => {
    expect(expiryWarning({ ...base, self_signed: true, expires_soon: true })).toBeNull();
    expect(
      expiryWarning({ ...base, self_signed: true, expires_soon: true, expired: true }),
    ).toMatch(/has expired/);
  });
});

describe("byteLength", () => {
  it("counts UTF-8 bytes", () => {
    expect(byteLength("abc")).toBe(3);
    expect(byteLength("é")).toBe(2);
  });
});
