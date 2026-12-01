import { infiniteQueryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

/** One audit log entry. */
export interface AuditEntry {
  id: number;
  time: string;
  /** The account that acted; null for none, such as a failed sign-in. */
  actor_id: number | null;
  /**
   * The account's username when the entry was written, so it outlives the
   * account. For a failed sign-in, the account whose username was tried,
   * or empty if no account has it.
   */
  actor_name: string;
  /** The address the request came from; empty if unknown. */
  client_addr: string;
  /** A stable dotted code, such as "device.approve". */
  action: string;
  target_type: string;
  target_id: string;
  summary: string;
}

export interface AuditPage {
  entries: AuditEntry[];
  /** The cursor for the next, older page; empty on the last page. */
  next_cursor: string;
}

/** Where a page starts: the cursor, and the time a relative range ends. */
interface AuditPageParam {
  cursor: string;
  /** Undefined for the first page, which ranges back from now. */
  now?: Date;
}

/** The kinds of action the audit log can be filtered by, as prefixes. */
export const actionFilters: { value: string; label: string }[] = [
  { value: "", label: "All actions" },
  { value: "auth.", label: "Sign-ins and account security" },
  { value: "auth.login_failed", label: "Failed sign-ins" },
  { value: "user.", label: "Users" },
  { value: "settings.", label: "Settings" },
  { value: "device.", label: "Devices" },
  { value: "interface.", label: "Interfaces" },
  { value: "subnet_label.", label: "Subnet labels" },
  { value: "snmp.", label: "SNMP" },
  { value: "tls.", label: "TLS certificate" },
  { value: "saved_view.", label: "Shared saved views" },
  { value: "backup.", label: "Backups" },
  { value: "restore.", label: "Restores" },
];

/** The time ranges the audit log can be filtered by. */
export type AuditRange = "all" | "1h" | "24h" | "7d" | "30d" | "90d" | "365d";

export const rangeFilters: { value: AuditRange; label: string; hours?: number }[] = [
  { value: "all", label: "Any time" },
  { value: "1h", label: "Last hour", hours: 1 },
  { value: "24h", label: "Last 24 hours", hours: 24 },
  { value: "7d", label: "Last 7 days", hours: 7 * 24 },
  { value: "30d", label: "Last 30 days", hours: 30 * 24 },
  { value: "90d", label: "Last 90 days", hours: 90 * 24 },
  { value: "365d", label: "Last year", hours: 365 * 24 },
];

export interface AuditFilters {
  /** A username; matched exactly, ignoring letter case. */
  actor: string;
  /** An action prefix from actionFilters. */
  action: string;
  range: AuditRange;
}

export const noAuditFilters: AuditFilters = { actor: "", action: "", range: "all" };

/** Entries per page. */
export const AUDIT_PAGE_SIZE = 50;

/**
 * Returns the API path for a page of entries. A time range is relative to
 * now, which the caller passes so it stays fixed while paging.
 */
export function auditLogPath(filters: AuditFilters, cursor: string, now: Date): string {
  const params = new URLSearchParams();
  const actor = filters.actor.trim();
  if (actor) {
    params.set("actor", actor);
  }
  if (filters.action) {
    params.set("action", filters.action);
  }
  const hours = rangeFilters.find((r) => r.value === filters.range)?.hours;
  if (hours) {
    params.set("since", new Date(now.getTime() - hours * 3_600_000).toISOString());
  }
  if (cursor) {
    params.set("cursor", cursor);
  }
  params.set("limit", String(AUDIT_PAGE_SIZE));
  return `/api/audit-log?${params}`;
}

/**
 * Pages of audit log entries, newest first. Each set of filters starts
 * over from the newest entry. A relative time range ends when the first
 * page is fetched, including when it is fetched again, and the pages after
 * it keep that end, so paging doesn't skip or repeat entries.
 */
export function auditLogQueryOptions(filters: AuditFilters) {
  return infiniteQueryOptions({
    queryKey: ["audit-log", filters] as const,
    queryFn: async ({ pageParam, signal }) => {
      const now = pageParam.now ?? new Date();
      const page = await apiFetch<AuditPage>(auditLogPath(filters, pageParam.cursor, now), {
        signal,
      });
      return { ...page, now };
    },
    initialPageParam: { cursor: "" } as AuditPageParam,
    getNextPageParam: (last): AuditPageParam | undefined =>
      last.next_cursor ? { cursor: last.next_cursor, now: last.now } : undefined,
  });
}

/** The label for an action filter value, or the value itself. */
export function actionFilterLabel(value: string): string {
  return actionFilters.find((f) => f.value === value)?.label ?? value;
}

/** Describes what an entry was done to, such as "device 3". */
export function auditTarget(entry: AuditEntry): string {
  if (!entry.target_type) {
    return "";
  }
  const type = entry.target_type.replaceAll("_", " ");
  return entry.target_id ? `${type} ${entry.target_id}` : type;
}
