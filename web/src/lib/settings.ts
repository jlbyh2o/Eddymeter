import { queryOptions, useQuery } from "@tanstack/react-query";
import { apiFetch, type ReferenceData } from "./api";

/** The settings admins change on the Settings page, by section. */
export interface Settings {
  organization: {
    name: string;
    /** IANA time zone name; empty when not set. */
    time_zone: string;
  };
  retention: { flow_days: number; hourly_days: number };
  collection: {
    /**
     * UDP listen addresses for NetFlow and IPFIX, such as ":2055" or
     * "192.0.2.1:4739". There is at least one.
     */
    listen_addrs: string[];
    /** UDP listen addresses for sFlow, such as ":6343"; may be empty. */
    sflow_listen_addrs: string[];
  };
  reference_data: ReferenceDataSettings;
  export: { raw_row_cap: number };
  /** Whether to check GitHub for a new release about once a day. */
  updates: { check: boolean };
  /** How many days audit log entries are kept. */
  audit: { retention_days: number };
}

export type SettingsSection = keyof Settings;

/**
 * Where AS and country data comes from. The server never returns the
 * MaxMind license key or the IPinfo or IP2Location token, only whether each
 * is set.
 */
export interface ReferenceDataSettings {
  /** One of the limits' geo_sources, such as "dbip-lite". */
  geo_source: string;
  maxmind_account_id: string;
  maxmind_license_key_set: boolean;
  ipinfo_token_set: boolean;
  ip2location_token_set: boolean;
}

/** What the reference data form sends: an empty secret keeps the saved one. */
export interface ReferenceDataInput {
  geo_source: string;
  maxmind_account_id: string;
  maxmind_license_key: string;
  ipinfo_token: string;
  ip2location_token: string;
}

/** The value each settings section is saved with. */
export type SettingsInput = Omit<Settings, "reference_data"> & {
  reference_data: ReferenceDataInput;
};

export interface GeoSource {
  id: string;
  name: string;
}

export interface SettingsLimits {
  max_organization_name: number;
  min_flow_retention_days: number;
  max_flow_retention_days: number;
  /** Hourly retention must also be at least the flow retention. */
  min_hourly_retention_days: number;
  max_hourly_retention_days: number;
  max_listen_addrs: number;
  max_raw_row_cap: number;
  min_audit_retention_days: number;
  max_audit_retention_days: number;
  geo_sources: GeoSource[];
}

/** Facts about the running server that the settings page shows. */
export interface ServerInfo {
  https_addr: string;
  /** Empty when the HTTP redirect is turned off. */
  http_addr: string;
  /** The environment variable that overrides the flow listen addresses. */
  flow_addrs_env: string;
  /** The addresses that variable sets, or null when it is not set. */
  flow_addrs_override: string[] | null;
  /** The addresses flows are received on now. */
  flow_listening: string[];
  /** Why configured addresses are missing from flow_listening, if they are. */
  flow_listen_problems: string[];
}

export interface SettingsResponse {
  settings: Settings;
  limits: SettingsLimits;
  server: ServerInfo;
}

export const settingsQueryOptions = queryOptions({
  queryKey: ["settings"] as const,
  queryFn: ({ signal }) => apiFetch<SettingsResponse>("/api/settings", { signal }),
});

const sectionPaths: Record<SettingsSection, string> = {
  organization: "organization",
  retention: "retention",
  collection: "collection",
  reference_data: "reference-data",
  export: "export",
  updates: "updates",
  audit: "audit",
};

/** Saves one settings section and returns the resulting settings. */
export function updateSettings<S extends SettingsSection>(
  section: S,
  value: SettingsInput[S],
): Promise<SettingsResponse> {
  return apiFetch<SettingsResponse>(`/api/settings/${sectionPaths[section]}`, {
    method: "PUT",
    body: value,
  });
}

export const referenceDataQueryKey = ["reference-data"] as const;

/** The outcome of testing an AS and country source's credentials. */
export interface CredentialTest {
  ok: boolean;
  /** The source refused the credentials, rather than could not be reached. */
  rejected?: boolean;
  message?: string;
}

/**
 * Checks that an AS and country source accepts the credentials, without
 * saving them. Empty ones are taken from the saved settings.
 */
export function testReferenceDataCredentials(input: ReferenceDataInput): Promise<CredentialTest> {
  return apiFetch<CredentialTest>("/api/settings/reference-data/test", {
    method: "POST",
    body: input,
  });
}

/** Asks the server to look for newer reference data now. */
export function checkReferenceData(): Promise<ReferenceData> {
  return apiFetch<ReferenceData>("/api/reference-data/check", { method: "POST" });
}

/** Returns the browser's time zone, or "UTC" if it is unknown. */
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/** Returns the IANA time zone names the browser knows, sorted, with UTC. */
export function listTimeZones(): string[] {
  let zones: string[] = [];
  try {
    zones = Intl.supportedValuesOf("timeZone");
  } catch {
    // Older browsers: only the browser's own zone and UTC are offered.
    zones = [browserTimeZone()];
  }
  return [...new Set([...zones, "UTC"])].sort();
}

/**
 * Returns the time zone to show times in: the organization's, or the
 * browser's if the organization has none set.
 */
export function effectiveTimeZone(settings: Settings | undefined): string {
  return settings?.organization.time_zone || browserTimeZone();
}

/**
 * The organization's time zone, for formatting times. It reads the settings
 * the app layout prefetches and doesn't fetch them itself, so components
 * that show times don't each make a request; until the settings arrive, it
 * returns the browser's zone.
 */
export function useTimeZone(): string {
  const settings = useQuery({ ...settingsQueryOptions, enabled: false });
  return effectiveTimeZone(settings.data?.settings);
}

/** Formats an ISO timestamp as a date and time in timeZone. */
export function formatDateTime(iso: string, timeZone: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return new Intl.DateTimeFormat(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone,
  }).format(date);
}

/**
 * Splits the text of the listen address box into addresses. Entries may be
 * separated by line breaks, spaces, commas, or semicolons; blanks and
 * repeats are dropped. The server validates the rest.
 */
export function parseListenAddrs(text: string): string[] {
  const seen = new Set<string>();
  for (const part of text.split(/[\s,;]+/)) {
    if (part !== "") {
      seen.add(part);
    }
  }
  return [...seen];
}

/** Formats listen addresses for the address box: ":2055" becomes "2055". */
export function formatListenAddrs(addrs: string[]): string {
  return addrs.map((a) => (a.startsWith(":") ? a.slice(1) : a)).join("\n");
}

/**
 * Parses a whole number typed into a field and checks it is within bounds.
 * It returns the number, or a message saying what to enter.
 */
export function parseWholeNumber(
  text: string,
  min: number,
  max: number,
): { value: number } | { error: string } {
  const cleaned = text.trim().replace(/[,_\s]/g, "");
  const value = Number(cleaned);
  if (!/^\d+$/.test(cleaned) || value < min || value > max) {
    return {
      error: `Enter a whole number from ${min.toLocaleString("en-US")} to ${max.toLocaleString("en-US")}.`,
    };
  }
  return { value };
}
