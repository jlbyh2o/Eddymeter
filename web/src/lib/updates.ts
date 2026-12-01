import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

/** A published Flowalyzer release. */
export interface Release {
  /** Semantic version, such as "1.3.0". */
  version: string;
  /** Git tag, such as "v1.3.0". */
  tag: string;
  /** The release notes page. */
  url: string;
  published_at: string | null;
}

/** What the server knows about new releases, from /api/updates (admins only). */
export interface UpdateStatus {
  /** Whether the check is turned on in Settings. */
  enabled: boolean;
  current_version: string;
  /** Development builds are never checked. */
  development_build: boolean;
  /** Whether latest_release is newer than the running version. */
  update_available: boolean;
  latest_release: Release | null;
  /** When the last check succeeded, or null. */
  checked_at: string | null;
}

/** The commands that upgrade a Docker Compose install. */
export const UPGRADE_COMMAND = "docker compose pull && docker compose up -d";

export const updateStatusQueryOptions = queryOptions({
  queryKey: ["updates"] as const,
  queryFn: ({ signal }) => apiFetch<UpdateStatus>("/api/updates", { signal }),
  // The server checks about once a day; there's no hurry to notice.
  staleTime: 60 * 60_000,
  refetchInterval: 6 * 60 * 60_000,
  retry: false,
});

/** The localStorage key holding the release version an admin dismissed. */
export const DISMISSED_UPDATE_KEY = "flowalyzer-dismissed-update";

/** Reports whether the notice for version was dismissed in this browser. */
export function isUpdateDismissed(version: string): boolean {
  try {
    return localStorage.getItem(DISMISSED_UPDATE_KEY) === version;
  } catch {
    return false;
  }
}

/**
 * Remembers in this browser that the notice for version was dismissed. A
 * newer release shows the notice again.
 */
export function dismissUpdate(version: string) {
  try {
    localStorage.setItem(DISMISSED_UPDATE_KEY, version);
  } catch {
    // Without storage, the notice is hidden until the page is reloaded.
  }
}
