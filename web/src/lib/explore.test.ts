import { describe, expect, it } from "vitest";
import {
  addCondition,
  addConditions,
  type BuilderItem,
  type Chip,
  chipText,
  composeFilter,
  DEFAULT_VIEW,
  draftsFromBuilder,
  quoteValue,
  rangeRequest,
  searchFromView,
  selectedDirections,
  validateExploreSearch,
  valueText,
  viewFromSearch,
  withDirections,
} from "./explore";

describe("URL state", () => {
  it("leaves defaults out of the URL", () => {
    expect(searchFromView(DEFAULT_VIEW)).toEqual({});
    expect(viewFromSearch({})).toEqual(DEFAULT_VIEW);
  });

  it("round-trips a full view", () => {
    const view = {
      filter: 'internal.subnet = "Guest WiFi" and direction in (outbound, inbound)',
      range: "7d",
      groupBy: ["internal.host", "remote.as"],
      metric: "bytes" as const,
      chart: "line" as const,
      limit: 20,
      includeIgnored: true,
    };
    const search = searchFromView(view);
    expect(search).toEqual({
      f: view.filter,
      r: "7d",
      g: "internal.host,remote.as",
      m: "bytes",
      c: "line",
      n: 20,
      ig: 1,
    });
    // Through the URL and back.
    const params = new URLSearchParams(
      Object.entries(search).map(([k, v]) => [k, String(v)]) as [string, string][],
    );
    const raw = Object.fromEntries(params.entries());
    expect(viewFromSearch(validateExploreSearch(raw))).toEqual({
      ...view,
      from: undefined,
      to: undefined,
    });
  });

  it("prefers an absolute range", () => {
    const view = {
      ...DEFAULT_VIEW,
      range: "24h",
      from: "2026-11-30T10:00:00.000Z",
      to: "2026-11-30T11:00:00.000Z",
    };
    expect(searchFromView(view)).toEqual({ from: view.from, to: view.to });
    expect(rangeRequest(view)).toEqual({ from: view.from, to: view.to });
    expect(rangeRequest(DEFAULT_VIEW)).toEqual({ range: "1h" });
  });

  it("keeps the Sankey chart type", () => {
    const view = {
      ...DEFAULT_VIEW,
      chart: "sankey" as const,
      groupBy: ["internal.host", "service"],
    };
    const search = searchFromView(view);
    expect(search).toEqual({ c: "sankey", g: "internal.host,service" });
    expect(viewFromSearch(validateExploreSearch({ ...search }))).toEqual(view);
    expect(validateExploreSearch({ c: "area" })).toEqual({ c: "area" });
    expect(searchFromView({ ...DEFAULT_VIEW, chart: "area" })).toEqual({});
  });

  it("keeps an explicitly empty group-by", () => {
    expect(searchFromView({ ...DEFAULT_VIEW, groupBy: [] })).toEqual({ g: "" });
    expect(viewFromSearch({ g: "" }).groupBy).toEqual([]);
  });

  it("drops invalid values", () => {
    expect(
      validateExploreSearch({
        r: "1y",
        m: "watts",
        c: "pie",
        n: 500,
        ig: "yes",
        from: "2026-11-30T11:00:00Z",
        to: "2026-11-30T10:00:00Z",
      }),
    ).toEqual({});
    expect(validateExploreSearch({ from: "nope", to: "2026-11-30T10:00:00Z" })).toEqual({});
    expect(validateExploreSearch({ n: "5", ig: "1", r: "15m" })).toEqual({ n: 5, ig: 1, r: "15m" });
  });
});

function chip(field: string, op: Chip["op"], ...values: string[]): Chip {
  const c = { field, op, values: values.map((text) => ({ text, label: text.replace(/"/g, "") })) };
  return { ...c, field_label: field, op_label: op, text: chipText(c) };
}

describe("chips and filter text", () => {
  it("quotes values only when needed", () => {
    expect(quoteValue("ether1")).toBe("ether1");
    expect(quoteValue("10.0.0.0/8")).toBe("10.0.0.0/8");
    expect(quoteValue("Guest WiFi")).toBe('"Guest WiFi"');
    expect(quoteValue("in")).toBe('"in"');
    expect(quoteValue('say "hi"\\')).toBe('"say \\"hi\\"\\\\"');
    expect(valueText('  "Already quoted" ')).toBe('"Already quoted"');
    expect(valueText("none")).toBe("none");
    expect(valueText("O'Brien Net")).toBe('"O\'Brien Net"');
  });

  it("writes chips", () => {
    expect(chipText({ field: "dst.port", op: "=", values: [{ text: "443", label: "443" }] })).toBe(
      "dst.port = 443",
    );
    expect(chipText({ field: "dst.port", op: "in", values: [{ text: "443", label: "" }] })).toBe(
      "dst.port in (443)",
    );
    expect(
      chipText({
        field: "src.addr",
        op: "not within",
        values: [
          { text: "Accounting", label: "" },
          { text: "10.0.0.0/8", label: "" },
        ],
      }),
    ).toBe("src.addr not within (Accounting, 10.0.0.0/8)");
  });

  it("maps the builder model to text and back", () => {
    const builder: BuilderItem[] = [
      { kind: "chip", chip: chip("internal.subnet", "!=", '"Guest WiFi"'), text: "" },
      {
        kind: "or",
        chips: [chip("service", "=", "https"), chip("dst.port", "in", "80", "8080")],
        text: "",
      },
      { kind: "text", text: "not (protocol = tcp or protocol = udp)" },
    ];
    const items = draftsFromBuilder(builder);
    expect(composeFilter(items)).toBe(
      'internal.subnet != "Guest WiFi" and (service = https or dst.port in (80, 8080)) and not (protocol = tcp or protocol = udp)',
    );

    // Removing a chip from an OR group leaves a plain chip.
    const [first, group] = items;
    if (group?.kind !== "or" || !first) {
      throw new Error("unexpected items");
    }
    expect(composeFilter([first, { kind: "or", chips: group.chips.slice(1) }])).toBe(
      'internal.subnet != "Guest WiFi" and dst.port in (80, 8080)',
    );
    // An emptied group disappears.
    expect(composeFilter([{ kind: "or", chips: [] }, first])).toBe(
      'internal.subnet != "Guest WiFi"',
    );
    expect(composeFilter([])).toBe("");
  });

  it("adds conditions from the table", () => {
    const items: BuilderItem[] = [
      { kind: "or", chips: [], text: "(service = https or service = http)" },
    ];
    expect(addCondition("", null, "internal.host = 10.0.20.15")).toBe("internal.host = 10.0.20.15");
    expect(addCondition("service = https or service = http", items, "direction = outbound")).toBe(
      "(service = https or service = http) and direction = outbound",
    );
    expect(addCondition("a = 1 or b = 2", null, "c = 3")).toBe("(a = 1 or b = 2) and c = 3");
    // Adding a condition that is already there changes nothing.
    expect(
      addCondition(
        "service = https or service = http",
        items,
        "(service = https or service = http)",
      ),
    ).toBe("service = https or service = http");
  });

  it("adds several conditions at once, such as both ends of a Sankey link", () => {
    const items: BuilderItem[] = [
      { kind: "chip", chip: chip("service", "=", "dns"), text: "service = dns" },
    ];
    expect(addConditions("", null, ["a = 1", "b = 2", "a = 1"])).toBe("a = 1 and b = 2");
    expect(addConditions("service = dns", items, ["service = dns", "remote.as = 13335"])).toBe(
      "service = dns and remote.as = 13335",
    );
    expect(addConditions("service = dns", items, ["service = dns"])).toBe("service = dns");
    expect(addConditions("a = 1 or b = 2", null, ["c = 3", "d = 4"])).toBe(
      "(a = 1 or b = 2) and c = 3 and d = 4",
    );
  });

  it("sets the direction quick filter", () => {
    const items: BuilderItem[] = [
      {
        kind: "chip",
        chip: chip("direction", "in", "outbound", "inbound"),
        text: "direction in (outbound, inbound)",
      },
      { kind: "chip", chip: chip("service", "=", "dns"), text: "service = dns" },
    ];
    expect(selectedDirections(items)).toEqual(["inbound", "outbound"]);
    expect(selectedDirections(null)).toEqual([]);
    expect(withDirections(items, ["router"])).toBe("service = dns and direction = router");
    expect(withDirections(items, [])).toBe("service = dns");
    expect(withDirections([], ["outbound", "inbound"])).toBe("direction in (outbound, inbound)");
  });
});
