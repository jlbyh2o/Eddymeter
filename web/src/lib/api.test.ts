import { afterEach, describe, expect, it, vi } from "vitest";
import { fetchHealth } from "./api";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("fetchHealth", () => {
  it("returns the parsed health response", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ status: "ok", version: "dev" })),
    );
    await expect(fetchHealth()).resolves.toEqual({ status: "ok", version: "dev" });
  });

  it("throws on an error status", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("down", { status: 503 })),
    );
    await expect(fetchHealth()).rejects.toThrow("HTTP 503");
  });
});
