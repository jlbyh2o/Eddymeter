import { afterEach, describe, expect, it, vi } from "vitest";
import {
  ApiError,
  apiFetch,
  fetchHealth,
  fetchReferenceData,
  fieldError,
  geoDataOffline,
  geoKeyRejected,
  isUnauthorized,
} from "./api";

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

describe("apiFetch", () => {
  it("sends a JSON body and decodes the response", async () => {
    const fetchMock = vi.fn(async () => Response.json({ id: 1 }));
    vi.stubGlobal("fetch", fetchMock);

    await expect(apiFetch("/api/users", { method: "POST", body: { a: 1 } })).resolves.toEqual({
      id: 1,
    });
    const [path, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/users");
    expect(init.method).toBe("POST");
    expect(init.body).toBe('{"a":1}');
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("application/json");
  });

  it("omits Content-Type without a body", async () => {
    const fetchMock = vi.fn(async () => Response.json({}));
    vi.stubGlobal("fetch", fetchMock);
    await apiFetch("/api/users");
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(init.headers).not.toHaveProperty("Content-Type");
  });

  it("carries the server's messages for invalid fields", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json(
          {
            error: "Port 2055 is listed more than once.",
            fields: { listen_addrs: "Port 2055 is listed more than once.", bad: 3 },
          },
          { status: 400 },
        ),
      ),
    );
    const error = await apiFetch("/api/settings/collection", { method: "PUT", body: {} }).catch(
      (e: unknown) => e,
    );
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).fields).toEqual({
      listen_addrs: "Port 2055 is listed more than once.",
    });
    expect(fieldError(error, "listen_addrs")).toBe("Port 2055 is listed more than once.");
    expect(fieldError(new Error("x"), "listen_addrs")).toBeUndefined();
  });

  it("returns undefined for 204 No Content", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(null, { status: 204 })),
    );
    await expect(apiFetch("/api/auth/logout", { method: "POST" })).resolves.toBeUndefined();
  });

  it("throws an ApiError with the server's message", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: "username is already taken" }, { status: 409 })),
    );
    const error = await apiFetch("/api/users").catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 409, message: "username is already taken" });
  });

  it("falls back to a generic message for non-JSON errors", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("oops", { status: 502 })),
    );
    await expect(apiFetch("/api/users")).rejects.toThrow("Request failed: HTTP 502");
  });
});

describe("isUnauthorized", () => {
  it("recognizes only 401 API errors", () => {
    expect(isUnauthorized(new ApiError(401, "not signed in"))).toBe(true);
    expect(isUnauthorized(new ApiError(403, "forbidden"))).toBe(false);
    expect(isUnauthorized(new Error("401"))).toBe(false);
  });
});

describe("fetchReferenceData", () => {
  it("returns the parsed status", async () => {
    const body = { datasets: [{ name: "iana", loaded: true, state: "ok" }] };
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json(body)),
    );
    await expect(fetchReferenceData()).resolves.toEqual(body);
  });

  it("throws on an error status", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("missing", { status: 404 })),
    );
    await expect(fetchReferenceData()).rejects.toThrow("HTTP 404");
  });
});

describe("geoDataOffline", () => {
  const base = {
    description: "",
    source: "DB-IP Lite",
    sourceId: "dbip-lite",
    version: "",
  } as const;

  it("is true only when an IP database could not be downloaded", () => {
    expect(
      geoDataOffline({
        datasets: [{ ...base, name: "country", loaded: false, state: "offline" }],
      }),
    ).toBe(true);
    expect(
      geoDataOffline({
        datasets: [{ ...base, name: "country", loaded: true, state: "offline" }],
      }),
    ).toBe(false);
    expect(
      geoDataOffline({
        datasets: [{ ...base, name: "asn", loaded: false, state: "error" }],
      }),
    ).toBe(true);
    expect(
      geoDataOffline({
        datasets: [{ ...base, name: "asn", loaded: false, state: "rejected" }],
      }),
    ).toBe(true);
    expect(
      geoDataOffline({
        datasets: [{ ...base, name: "asn", loaded: false, state: "pending" }],
      }),
    ).toBe(false);
    expect(
      geoDataOffline({ datasets: [{ ...base, name: "iana", loaded: false, state: "offline" }] }),
    ).toBe(false);
  });
});

describe("geoKeyRejected", () => {
  const base = { description: "", source: "", sourceId: "", version: "", loaded: true } as const;

  it("is true when the AS or country source refused the key", () => {
    expect(geoKeyRejected({ datasets: [{ ...base, name: "asn", state: "rejected" }] })).toBe(true);
    expect(geoKeyRejected({ datasets: [{ ...base, name: "asn", state: "error" }] })).toBe(false);
  });
});
