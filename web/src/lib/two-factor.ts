import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";

/** The signed-in user's two-factor state. */
export interface TwoFactorStatus {
  enabled: boolean;
  recovery_codes_left: number;
  /** Whether an admin requires two-factor for every user. */
  required: boolean;
}

export const twoFactorQueryOptions = queryOptions({
  queryKey: ["auth", "two-factor"] as const,
  queryFn: ({ signal }) => apiFetch<TwoFactorStatus>("/api/auth/two-factor", { signal }),
});

/** A new TOTP key to add to an authenticator app. */
export interface Enrollment {
  /** The key in base32, for typing into an app by hand. */
  secret: string;
  /** The otpauth:// URI to show as a QR code. */
  uri: string;
}

/** Starts two-factor setup, replacing any earlier unfinished setup. */
export function beginEnrollment(): Promise<Enrollment> {
  return apiFetch<Enrollment>("/api/auth/two-factor/setup", { method: "POST" });
}

/**
 * Turns two-factor on after checking the user's password and a code from the
 * app, and returns the recovery codes. Other sessions of the user end.
 */
export async function confirmEnrollment(password: string, code: string): Promise<string[]> {
  const body = await apiFetch<{ recovery_codes: string[] }>("/api/auth/two-factor/enable", {
    method: "POST",
    body: { password, code },
  });
  return body.recovery_codes;
}

export function disableTwoFactor(password: string): Promise<void> {
  return apiFetch<void>("/api/auth/two-factor/disable", { method: "POST", body: { password } });
}

/** Replaces the recovery codes and returns the new ones. */
export async function regenerateRecoveryCodes(password: string): Promise<string[]> {
  const body = await apiFetch<{ recovery_codes: string[] }>("/api/auth/two-factor/recovery-codes", {
    method: "POST",
    body: { password },
  });
  return body.recovery_codes;
}

/** Sets whether every user must use two-factor (admins only). */
export function setTwoFactorRequired(required: boolean): Promise<{ required: boolean }> {
  return apiFetch<{ required: boolean }>("/api/auth/two-factor/policy", {
    method: "PUT",
    body: { required },
  });
}

/** Turns off two-factor for another user and signs them out (admins only). */
export function resetTwoFactor(userId: number): Promise<void> {
  return apiFetch<void>(`/api/users/${userId}/two-factor`, { method: "DELETE" });
}

/** Formats a base32 key in groups of four, so it is easier to type. */
export function groupSecret(secret: string): string {
  return secret.replace(/(.{4})(?=.)/g, "$1 ");
}

/** Reports whether a TOTP code looks complete: six digits, ignoring spaces. */
export function isCompleteCode(code: string): boolean {
  return /^\d{6}$/.test(code.replace(/[\s-]/g, ""));
}
