import { QueryClient } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  displayName,
  MIN_PASSWORD_LENGTH,
  meQueryOptions,
  safeRedirect,
  validateNewPassword,
} from "./auth";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("safeRedirect", () => {
  it("keeps paths on this site", () => {
    expect(safeRedirect("/users")).toBe("/users");
    expect(safeRedirect("/explore?range=1h#top")).toBe("/explore?range=1h#top");
  });

  it("rejects other sites and odd values", () => {
    for (const target of [
      undefined,
      42,
      "",
      "users",
      "https://evil.example/",
      "//evil.example/",
      "/\\evil.example",
      "javascript:alert(1)",
    ]) {
      expect(safeRedirect(target)).toBe("/");
    }
  });

  it("does not loop back to the login or setup page", () => {
    expect(safeRedirect("/login?redirect=/users")).toBe("/");
    expect(safeRedirect("/setup")).toBe("/");
  });
});

describe("validateNewPassword", () => {
  const ok = "x".repeat(MIN_PASSWORD_LENGTH);

  it("accepts a long enough matching password", () => {
    expect(validateNewPassword(ok, ok)).toBeNull();
  });

  it("rejects short passwords", () => {
    const short = "x".repeat(MIN_PASSWORD_LENGTH - 1);
    expect(validateNewPassword(short, short)).toMatch(/at least 12 characters/);
  });

  it("counts characters, not UTF-16 code units", () => {
    const emoji = "🔒".repeat(MIN_PASSWORD_LENGTH - 1);
    expect(validateNewPassword(emoji, emoji)).not.toBeNull();
  });

  it("rejects a mismatched confirmation", () => {
    expect(validateNewPassword(ok, `${ok}!`)).toBe("Passwords do not match.");
  });
});

describe("displayName", () => {
  it("prefers the display name and falls back to the username", () => {
    expect(displayName({ username: "alice", display_name: "Alice A." })).toBe("Alice A.");
    expect(displayName({ username: "alice", display_name: "  " })).toBe("alice");
  });
});

describe("meQueryOptions", () => {
  it("returns null when there is no session", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: "not signed in" }, { status: 401 })),
    );
    await expect(new QueryClient().fetchQuery(meQueryOptions)).resolves.toBeNull();
  });

  it("returns the signed-in user", async () => {
    const user = { id: 1, username: "admin", role: "admin" };
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json(user)),
    );
    await expect(new QueryClient().fetchQuery(meQueryOptions)).resolves.toEqual(user);
  });

  it("throws on other errors", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: "internal error" }, { status: 500 })),
    );
    await expect(new QueryClient().fetchQuery(meQueryOptions)).rejects.toThrow("internal error");
  });
});
