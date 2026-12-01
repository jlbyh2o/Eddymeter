import { apiFetch, responseError } from "./api";

/** The shortest passphrase a backup can be encrypted with. */
export const MIN_PASSPHRASE_LENGTH = 12;

/** The largest backup file the server accepts. */
export const MAX_BACKUP_BYTES = 20 * 1024 * 1024;

/** What a configuration backup holds, as the server reports it. */
export interface BackupSummary {
  /** The backup format version. */
  version: number;
  /** The Flowalyzer version that made the backup. */
  flowalyzer_version: string;
  created_at: string;
  users: number;
  admins: number;
  devices: number;
  interfaces: number;
  snmp_devices: number;
  subnet_labels: number;
  saved_views: number;
  tls_certificate: boolean;
  organization_name: string;
  /** Parts of the backup a restore couldn't apply as they were. */
  warnings?: string[];
}

/**
 * Checks a passphrase for a new backup and its confirmation, returning a
 * message for the user, or null if they are fine.
 */
export function passphraseProblem(passphrase: string, confirmation: string): string | null {
  if ([...passphrase].length < MIN_PASSPHRASE_LENGTH) {
    return `Use a passphrase of at least ${MIN_PASSPHRASE_LENGTH} characters.`;
  }
  if (passphrase !== confirmation) {
    return "The passphrases don't match.";
  }
  return null;
}

/** A downloaded backup file. */
export interface BackupFile {
  blob: Blob;
  filename: string;
}

/** Makes a backup encrypted with passphrase and returns the file. */
export async function downloadBackup(passphrase: string): Promise<BackupFile> {
  const response = await fetch("/api/backup", {
    method: "POST",
    headers: { Accept: "application/json", "Content-Type": "application/json" },
    body: JSON.stringify({ passphrase }),
    credentials: "same-origin",
  });
  if (!response.ok) {
    throw await responseError(response);
  }
  return {
    blob: await response.blob(),
    filename: filenameFrom(response.headers.get("Content-Disposition")),
  };
}

/** Returns the file name from a Content-Disposition header. */
export function filenameFrom(disposition: string | null): string {
  const match = disposition?.match(/filename="([^"]+)"/);
  return match?.[1] ?? "flowalyzer-backup.json";
}

/** Saves a file through the browser's download. */
export function saveFile({ blob, filename }: BackupFile): void {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  document.body.append(link);
  link.click();
  link.remove();
  // Revoked later, so the browser has started reading it.
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

/**
 * Checks a backup file with its passphrase on a fresh install and returns
 * what it holds. The file is sent as text, exactly as it was read.
 */
export async function checkBackup(backup: string, passphrase: string): Promise<BackupSummary> {
  const res = await apiFetch<{ summary: BackupSummary }>("/api/setup/restore/check", {
    method: "POST",
    body: { backup, passphrase },
  });
  return res.summary;
}

/** Restores a backup on a fresh install. */
export async function restoreBackup(backup: string, passphrase: string): Promise<BackupSummary> {
  const res = await apiFetch<{ summary: BackupSummary }>("/api/setup/restore", {
    method: "POST",
    body: { backup, passphrase },
  });
  return res.summary;
}

/** Describes a count, such as "1 device" or "3 devices". */
export function count(n: number, one: string, many: string): string {
  return `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;
}
