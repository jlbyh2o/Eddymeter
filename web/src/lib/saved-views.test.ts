import { describe, expect, it } from "vitest";
import { validateExploreSearch } from "./explore";
import {
  canOpen,
  type SavedView,
  searchForView,
  viewChanged,
  viewStateFromSearch,
} from "./saved-views";

function saved(search: Record<string, unknown>, version = 1): SavedView {
  return {
    id: 5,
    name: "Top talkers",
    owner_id: 1,
    owner_name: "alice",
    shared: false,
    state: { version, search },
    created_at: "2026-11-30T12:00:00Z",
    updated_at: "2026-11-30T12:00:00Z",
    mine: true,
    can_edit: true,
  };
}

describe("viewStateFromSearch", () => {
  it("saves the URL state with defaults filled in, without the view ID", () => {
    expect(
      viewStateFromSearch({ f: "service = https", r: "7d", g: "direction", n: 20, view: 5 }),
    ).toEqual({
      version: 1,
      search: { f: "service = https", r: "7d", g: "direction", m: "bps", c: "area", n: 20 },
    });
  });

  it("keeps absolute ranges absolute", () => {
    const from = "2026-11-01T00:00:00.000Z";
    const to = "2026-11-02T00:00:00.000Z";
    const { search } = viewStateFromSearch({ r: "7d", from, to });
    expect(search.from).toBe(from);
    expect(search.to).toBe(to);
    expect(search.r).toBeUndefined();
  });
});

describe("searchForView", () => {
  it("opens the saved state with the view's ID, dropping invalid values", () => {
    expect(searchForView(saved({ r: "30d", m: "bytes", n: 999, x: "unknown" }))).toEqual({
      r: "30d",
      m: "bytes",
      view: 5,
    });
  });

  it("round-trips through the URL validator", () => {
    const search = { f: "a = b", r: "24h", c: "line" as const, ig: 1 as const, view: 5 };
    expect(
      validateExploreSearch({ ...searchForView(saved(viewStateFromSearch(search).search)) }),
    ).toEqual({ ...search, g: "direction", m: "bps", n: 10 });
  });
});

describe("viewChanged", () => {
  const view = saved({ r: "7d", n: 20 });

  it("is false for the same state, however it is written", () => {
    expect(viewChanged({ n: 20, r: "7d", view: 5 }, view)).toBe(false);
    expect(viewChanged({ n: 20, r: "7d", g: "direction", m: "bps" }, view)).toBe(false);
    expect(viewChanged({}, saved({ r: "1h" }))).toBe(false);
    expect(
      viewChanged({ r: "7d", n: 20 }, saved(viewStateFromSearch({ r: "7d", n: 20 }).search)),
    ).toBe(false);
  });

  it("is true when anything differs", () => {
    expect(viewChanged({ r: "7d", view: 5 }, view)).toBe(true);
    expect(viewChanged({ r: "7d", n: 20, f: "a = b" }, view)).toBe(true);
  });
});

describe("canOpen", () => {
  it("opens only state versions this UI knows", () => {
    expect(canOpen(saved({}))).toBe(true);
    expect(canOpen(saved({}, 2))).toBe(false);
  });
});
