import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

export type SNMPVersion = "v2c" | "v3";
export type SecurityLevel = "noAuthNoPriv" | "authNoPriv" | "authPriv";
export type AuthProtocol = "MD5" | "SHA" | "SHA-224" | "SHA-256" | "SHA-384" | "SHA-512";
export type PrivProtocol = "DES" | "AES" | "AES-192" | "AES-256" | "AES-192-C" | "AES-256-C";

/** A device's SNMP settings and latest poll, from /api/devices/{id}/snmp. */
export interface SNMPSettings {
  /** False for a device without SNMP settings. */
  configured: boolean;
  enabled: boolean;
  version: SNMPVersion | "";
  port: number;
  /** The address polled; "" means the device's address. */
  target: string;
  security_level: SecurityLevel | "";
  username: string;
  auth_protocol: AuthProtocol | "";
  priv_protocol: PrivProtocol | "";
  /** Secrets are never returned, only whether they are set. */
  community_set: boolean;
  auth_key_set: boolean;
  priv_key_set: boolean;
  last_poll: string | null;
  last_success: string | null;
  /** Why the latest poll failed; "" if it succeeded. */
  last_error: string;
  /** Interfaces found by the latest successful poll. */
  interfaces: number;
  /** Null while polling is off. */
  next_poll: string | null;
  interval_seconds: number;
  updated_at: string | null;
  /** What the device's SNMP agent says about itself; null until a poll reads it. */
  detected: DetectedVendor | null;
}

/** A device's vendor as detected over SNMP from its sysObjectID and sysDescr. */
export interface DetectedVendor {
  /** The vendor's name, such as "MikroTik RouterOS"; "" if Eddymeter doesn't know it. */
  vendor: string;
  /** The ID of the device guide for the vendor; "" if there is none. */
  guide: string;
  sys_object_id: string;
  sys_descr: string;
}

/** The settings form. Empty secrets keep the stored ones. */
export interface SNMPForm {
  enabled: boolean;
  version: SNMPVersion;
  port: number;
  target: string;
  community: string;
  security_level: SecurityLevel;
  username: string;
  auth_protocol: AuthProtocol;
  auth_key: string;
  priv_protocol: PrivProtocol;
  priv_key: string;
}

/** An interface found by a test poll. */
export interface SNMPInterface {
  ifindex: number;
  name: string;
  description: string;
  /** Bits per second; 0 means unknown. */
  speed: number;
}

/** A device guide's SNMP commands, from /api/exporter-setup/scripts/{script}/snmp. */
export interface SNMPScriptSetup {
  address: string;
  setup: string;
  /** Locks down the access the device grants by default; empty if there is none. */
  restrict: string;
  undo: string;
  verify: string;
  /** True when a community or key was missing and a placeholder stands in. */
  placeholders: boolean;
}

export const SECURITY_LEVELS: { value: SecurityLevel; label: string }[] = [
  { value: "authPriv", label: "Authentication and encryption (authPriv)" },
  { value: "authNoPriv", label: "Authentication only (authNoPriv)" },
  { value: "noAuthNoPriv", label: "No authentication (noAuthNoPriv)" },
];

export const AUTH_PROTOCOLS: { value: AuthProtocol; label: string }[] = [
  { value: "SHA-256", label: "SHA-256" },
  { value: "SHA-384", label: "SHA-384" },
  { value: "SHA-512", label: "SHA-512" },
  { value: "SHA-224", label: "SHA-224" },
  { value: "SHA", label: "SHA (SHA-1)" },
  { value: "MD5", label: "MD5 (obsolete)" },
];

export const PRIV_PROTOCOLS: { value: PrivProtocol; label: string }[] = [
  { value: "AES", label: "AES (128-bit)" },
  { value: "AES-256", label: "AES-256" },
  { value: "AES-256-C", label: "AES-256 (Cisco)" },
  { value: "AES-192", label: "AES-192" },
  { value: "AES-192-C", label: "AES-192 (Cisco)" },
  { value: "DES", label: "DES (obsolete)" },
];

/** The shortest SNMPv3 key (internal/snmp). */
export const MIN_KEY_LENGTH = 8;
export const DEFAULT_SNMP_PORT = 161;

/** The form for a device's settings; secrets start empty. */
export function formFromSettings(s: SNMPSettings): SNMPForm {
  return {
    enabled: s.configured ? s.enabled : true,
    version: s.version || "v2c",
    port: s.port || DEFAULT_SNMP_PORT,
    target: s.target,
    community: "",
    security_level: s.security_level || "authPriv",
    username: s.username,
    auth_protocol: s.auth_protocol || "SHA-256",
    auth_key: "",
    priv_protocol: s.priv_protocol || "AES",
    priv_key: "",
  };
}

/**
 * Reports whether empty secrets in the form can keep the stored ones: the
 * server reuses them only with the same version, address, and (for SNMPv3)
 * user, so they are never sent anywhere else.
 */
export function keepsStoredSecrets(form: SNMPForm, saved: SNMPSettings): boolean {
  return (
    saved.configured &&
    saved.version === form.version &&
    form.target.trim() === saved.target &&
    (form.version === "v2c" || form.username.trim() === saved.username)
  );
}

/**
 * Returns a problem with the form, or null if it can be sent. Empty secrets
 * are fine when a stored one is kept.
 */
export function validateSNMPForm(form: SNMPForm, saved: SNMPSettings): string | null {
  if (!Number.isInteger(form.port) || form.port < 1 || form.port > 65535) {
    return "Enter a port from 1 to 65535.";
  }
  const keeps = keepsStoredSecrets(form, saved);
  if (form.version === "v2c") {
    return form.community === "" && !(keeps && saved.community_set) ? "Enter the community." : null;
  }
  if (form.username.trim() === "") {
    return "Enter the SNMPv3 user name.";
  }
  if (form.security_level === "noAuthNoPriv") {
    return null;
  }
  const keepsAuth = keeps && saved.auth_key_set;
  if (form.auth_key === "" ? !keepsAuth : [...form.auth_key].length < MIN_KEY_LENGTH) {
    return `Enter an authentication key of at least ${MIN_KEY_LENGTH} characters.`;
  }
  if (form.security_level === "authPriv") {
    const keepsPriv = keeps && saved.priv_key_set;
    if (form.priv_key === "" ? !keepsPriv : [...form.priv_key].length < MIN_KEY_LENGTH) {
      return `Enter a privacy key of at least ${MIN_KEY_LENGTH} characters.`;
    }
  }
  return null;
}

export function snmpQueryKey(deviceId: number) {
  return ["snmp", deviceId] as const;
}

export function snmpQueryOptions(deviceId: number) {
  return queryOptions({
    queryKey: snmpQueryKey(deviceId),
    queryFn: ({ signal }) => apiFetch<SNMPSettings>(`/api/devices/${deviceId}/snmp`, { signal }),
    // The poll status changes in the background.
    refetchInterval: 30_000,
  });
}

export function saveSNMP(deviceId: number, form: SNMPForm): Promise<SNMPSettings> {
  return apiFetch(`/api/devices/${deviceId}/snmp`, { method: "PUT", body: form });
}

export function deleteSNMP(deviceId: number): Promise<void> {
  return apiFetch(`/api/devices/${deviceId}/snmp`, { method: "DELETE" });
}

/** Polls the device once with the form's settings, without saving them. */
export async function testSNMP(deviceId: number, form: SNMPForm): Promise<SNMPInterface[]> {
  const result = await apiFetch<{ interfaces: SNMPInterface[] }>(
    `/api/devices/${deviceId}/snmp/test`,
    { method: "POST", body: form },
  );
  return result.interfaces;
}

/**
 * A script guide's commands that let this server read the device over SNMP.
 * Some guides derive a value unique to each device from its ID, such as
 * VyOS's SNMPv3 engine ID.
 */
export function snmpScriptSetup(
  script: string,
  address: string,
  form: SNMPForm,
  deviceId: number,
): Promise<SNMPScriptSetup> {
  return apiFetch(`/api/exporter-setup/scripts/${encodeURIComponent(script)}/snmp`, {
    method: "POST",
    body: { ...form, address, device_id: deviceId },
  });
}

/** Formats an interface speed in bits per second: "1 Gb/s", "2.5 Gb/s", "100 Mb/s". */
export function formatSpeed(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) {
    return "";
  }
  const units: [number, string][] = [
    [1e12, "Tb/s"],
    [1e9, "Gb/s"],
    [1e6, "Mb/s"],
    [1e3, "kb/s"],
  ];
  for (const [size, unit] of units) {
    if (bps >= size) {
      const value = bps / size;
      return `${Number(value.toFixed(value < 10 ? 2 : 1))} ${unit}`;
    }
  }
  return `${bps} b/s`;
}
