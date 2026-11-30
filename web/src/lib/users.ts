import { queryOptions } from "@tanstack/react-query";
import { apiFetch } from "./api";
import type { Role, User } from "./auth";

export const usersQueryOptions = queryOptions({
  queryKey: ["users"] as const,
  queryFn: async ({ signal }) =>
    (await apiFetch<{ users: User[] }>("/api/users", { signal })).users,
});

export interface NewUser {
  username: string;
  display_name: string;
  password: string;
  role: Role;
}

export function createUser(user: NewUser): Promise<User> {
  return apiFetch<User>("/api/users", { method: "POST", body: user });
}

export function updateUser(
  id: number,
  update: { display_name?: string; role?: Role },
): Promise<User> {
  return apiFetch<User>(`/api/users/${id}`, { method: "PATCH", body: update });
}

export function resetPassword(id: number, password: string): Promise<void> {
  return apiFetch<void>(`/api/users/${id}/password`, { method: "POST", body: { password } });
}

export function deleteUser(id: number): Promise<void> {
  return apiFetch<void>(`/api/users/${id}`, { method: "DELETE" });
}
