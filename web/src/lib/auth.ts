import { queryOptions } from "@tanstack/react-query";
import { ApiError, apiFetch } from "./api";

export type Role = "admin" | "viewer";

export interface User {
  id: number;
  username: string;
  display_name: string;
  role: Role;
  created_at: string;
  last_login_at: string | null;
}

/** The server's minimum password length (internal/auth). */
export const MIN_PASSWORD_LENGTH = 12;

export const meQueryKey = ["auth", "me"] as const;

/**
 * The signed-in user, or null when there is no valid session. It is cached
 * until sign-in, sign-out, or a 401 response changes it.
 */
export const meQueryOptions = queryOptions({
  queryKey: meQueryKey,
  queryFn: async ({ signal }): Promise<User | null> => {
    try {
      return await apiFetch<User>("/api/auth/me", { signal });
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) {
        return null;
      }
      throw error;
    }
  },
  staleTime: Number.POSITIVE_INFINITY,
});

export const setupStatusQueryOptions = queryOptions({
  queryKey: ["setup", "status"] as const,
  queryFn: ({ signal }) => apiFetch<{ needs_setup: boolean }>("/api/setup/status", { signal }),
});

export function login(username: string, password: string): Promise<User> {
  return apiFetch<User>("/api/auth/login", { method: "POST", body: { username, password } });
}

export function logout(): Promise<void> {
  return apiFetch<void>("/api/auth/logout", { method: "POST" });
}

export interface NewAdmin {
  username: string;
  display_name: string;
  password: string;
}

/** Creates the first admin account, which only works on a new install. */
export function createFirstAdmin(admin: NewAdmin): Promise<User> {
  return apiFetch<User>("/api/setup/admin", { method: "POST", body: admin });
}

export function changePassword(currentPassword: string, newPassword: string): Promise<void> {
  return apiFetch<void>("/api/auth/password", {
    method: "POST",
    body: { current_password: currentPassword, new_password: newPassword },
  });
}

/**
 * Checks a new password and its confirmation the way the server will, and
 * returns an error message, or null if they are acceptable.
 */
export function validateNewPassword(password: string, confirmation: string): string | null {
  if ([...password].length < MIN_PASSWORD_LENGTH) {
    return `Password must be at least ${MIN_PASSWORD_LENGTH} characters.`;
  }
  if (password !== confirmation) {
    return "Passwords do not match.";
  }
  return null;
}

/**
 * Returns target if it is a path on this site, or "/" otherwise, so a
 * crafted login link cannot send the user to another site after sign-in.
 */
export function safeRedirect(target: unknown): string {
  if (typeof target !== "string" || !target.startsWith("/") || target.startsWith("//")) {
    return "/";
  }
  if (target.includes("\\") || target.startsWith("/login") || target.startsWith("/setup")) {
    return "/";
  }
  return target;
}

/** The name to show for a user. */
export function displayName(user: Pick<User, "username" | "display_name">): string {
  return user.display_name.trim() || user.username;
}
