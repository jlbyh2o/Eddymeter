import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

/** The setup wizard's steps, as the server names them (internal/wizard). */
export type StepId =
  | "welcome"
  | "admin"
  | "organization"
  | "collection"
  | "reference-data"
  | "device"
  | "interfaces"
  | "done";

export interface WizardStep {
  id: StepId;
  title: string;
  /** Steps that need a router sending flows may be skipped and finished later. */
  skippable?: boolean;
}

/** The wizard's steps, in order. */
export const wizardSteps: readonly WizardStep[] = [
  { id: "welcome", title: "Welcome" },
  { id: "admin", title: "Admin account" },
  { id: "organization", title: "Organization" },
  { id: "collection", title: "Collection" },
  { id: "reference-data", title: "Reference data" },
  { id: "device", title: "First device", skippable: true },
  { id: "interfaces", title: "Interfaces", skippable: true },
  { id: "done", title: "Done" },
];

/** Steps shown before the first admin exists, when nobody is signed in. */
const anonymousSteps: readonly StepId[] = ["welcome", "admin"];

/** The first step that needs a signed-in admin. */
export const FIRST_SIGNED_IN_STEP: StepId = "organization";

export function isStepId(value: unknown): value is StepId {
  return wizardSteps.some((s) => s.id === value);
}

/** Returns a step's position, from 0. */
export function stepIndex(id: StepId): number {
  return wizardSteps.findIndex((s) => s.id === id);
}

export function stepTitle(id: StepId): string {
  return wizardSteps[stepIndex(id)]?.title ?? id;
}

export function isSkippable(id: StepId): boolean {
  return wizardSteps[stepIndex(id)]?.skippable === true;
}

/** The step after id, or null on the last step. */
export function nextStep(id: StepId): StepId | null {
  return wizardSteps[stepIndex(id) + 1]?.id ?? null;
}

/** The step before id, or null on the first step. */
export function previousStep(id: StepId): StepId | null {
  const i = stepIndex(id);
  return wizardSteps[i - 1]?.id ?? null;
}

/** The wizard state saved on the server, from /api/setup/progress. */
export interface SetupProgress {
  /** The step the admin was last on; empty before they reached one. */
  step: StepId | "";
  /** Optional steps that were skipped and not finished since. */
  skipped: StepId[];
  completed: boolean;
  completed_at: string | null;
}

/**
 * Decides which step the wizard opens on.
 *
 * - On a new install, with nobody signed in, only the welcome and account
 *   steps are available.
 * - Otherwise a step asked for in the address wins, so a link can reopen a
 *   skipped step; then the step saved on the server, so a reload resumes
 *   where the admin left off; then the first signed-in step.
 */
export function resumeStep({
  signedIn,
  progress,
  requested,
}: {
  signedIn: boolean;
  progress: SetupProgress | null;
  requested?: StepId;
}): StepId {
  if (!signedIn) {
    return requested && anonymousSteps.includes(requested) ? requested : "welcome";
  }
  if (requested) {
    return requested;
  }
  const saved = progress?.step;
  if (saved && !anonymousSteps.includes(saved)) {
    return saved;
  }
  return FIRST_SIGNED_IN_STEP;
}

/**
 * Returns the skipped steps after leaving step: skipping adds it, finishing
 * it removes it. The result is in wizard order.
 */
export function updateSkipped(skipped: StepId[], step: StepId, skippedNow: boolean): StepId[] {
  const set = new Set(skipped);
  if (skippedNow) {
    set.add(step);
  } else {
    set.delete(step);
  }
  return wizardSteps.map((s) => s.id).filter((id) => set.has(id));
}

export type StepStatus = "complete" | "skipped" | "current" | "upcoming";

/** How the progress list shows step, while the wizard is on current. */
export function stepStatus(step: StepId, current: StepId, skipped: StepId[]): StepStatus {
  if (step === current) {
    return "current";
  }
  if (skipped.includes(step)) {
    return "skipped";
  }
  return stepIndex(step) < stepIndex(current) ? "complete" : "upcoming";
}

/** What the setup banner says for each step that can be skipped. */
export const skippedStepMessages: Partial<Record<StepId, string>> = {
  device: "add a device that sends flows",
  interfaces: "confirm interface roles",
};

/** Describes the unfinished steps for the setup banner, or null if none. */
export function unfinishedSetupMessage(skipped: StepId[]): string | null {
  const parts = skipped.map((s) => skippedStepMessages[s]).filter((m): m is string => !!m);
  if (parts.length === 0) {
    return null;
  }
  const text = parts.join(" and ");
  return `Setup isn't finished: ${text}.`;
}

export const setupProgressQueryKey = ["setup", "progress"] as const;

export const setupProgressQueryOptions = queryOptions({
  queryKey: setupProgressQueryKey,
  queryFn: ({ signal }) => apiFetch<SetupProgress>("/api/setup/progress", { signal }),
});

/** Saves the step the admin is on and the steps they skipped. */
export function saveSetupProgress(step: StepId, skipped: StepId[]): Promise<SetupProgress> {
  return apiFetch<SetupProgress>("/api/setup/progress", {
    method: "PUT",
    body: { step, skipped },
  });
}

/** Marks setup as finished. */
export function completeSetup(): Promise<SetupProgress> {
  return apiFetch<SetupProgress>("/api/setup/complete", { method: "POST" });
}

export type CheckStatus = "ok" | "warning" | "failed" | "unknown";

/** The wizard's system check, from /api/setup/system-check. */
export interface SystemCheck {
  status: CheckStatus;
  databases: { name: string; status: CheckStatus; version?: string; message?: string }[];
  memory: {
    status: CheckStatus;
    total_bytes: number;
    available_bytes: number;
    min_bytes: number;
    recommended_bytes: number;
    message?: string;
  };
  disk: {
    status: CheckStatus;
    path: string;
    total_bytes: number;
    free_bytes: number;
    min_free_bytes: number;
    recommended_free_bytes: number;
    message?: string;
  };
}

export const systemCheckQueryOptions = queryOptions({
  queryKey: ["setup", "system-check"] as const,
  queryFn: ({ signal }) => apiFetch<SystemCheck>("/api/setup/system-check", { signal }),
});

/** Reports whether a database is down, which stops the wizard going on. */
export function databasesDown(check: SystemCheck): boolean {
  return check.databases.some((d) => d.status === "failed");
}

/** Formats a size in binary units, such as "3.8 GiB", like the server does. */
export function formatBytes(n: number): string {
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  let value = n;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  if (unit === 0) {
    return `${n} B`;
  }
  const digits = value >= 100 || Number.isInteger(value) ? 0 : 1;
  return `${value.toFixed(digits)} ${units[unit]}`;
}
