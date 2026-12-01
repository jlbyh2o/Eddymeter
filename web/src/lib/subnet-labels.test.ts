import { afterEach, describe, expect, it, vi } from "vitest";
import {
  filterSubnetLabels,
  formatNetworkList,
  lookupSubnet,
  parseNetworkList,
  type SubnetLabel,
} from "./subnet-labels";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("parseNetworkList", () => {
  it("splits on line breaks, spaces, commas, and semicolons", () => {
    expect(parseNetworkList("10.0.20.0/24\n2001:db8:20::/48, 10.0.21.0/24;10.0.22.0/24 ")).toEqual([
      "10.0.20.0/24",
      "2001:db8:20::/48",
      "10.0.21.0/24",
      "10.0.22.0/24",
    ]);
  });

  it("drops blanks and repeats", () => {
    expect(parseNetworkList("\n\n 10.0.20.0/24 \n\n10.0.20.0/24\r\n")).toEqual(["10.0.20.0/24"]);
    expect(parseNetworkList("   ")).toEqual([]);
  });

  it("round-trips with formatNetworkList", () => {
    const cidrs = ["10.0.20.0/24", "2001:db8:20::/48"];
    expect(parseNetworkList(formatNetworkList(cidrs))).toEqual(cidrs);
  });
});

describe("filterSubnetLabels", () => {
  const label = (id: number, name: string, description: string, cidrs: string[]): SubnetLabel => ({
    id,
    name,
    description,
    internal: true,
    cidrs,
    created_at: "",
    updated_at: "",
  });
  const labels = [
    label(1, "Accounting", "Second floor", ["10.0.20.0/24"]),
    label(2, "Guest WiFi", "", ["192.168.50.0/24", "2001:db8:50::/48"]),
  ];

  it("returns everything for an empty query", () => {
    expect(filterSubnetLabels(labels, "  ")).toBe(labels);
  });

  it("matches names and descriptions ignoring case", () => {
    expect(filterSubnetLabels(labels, "wifi").map((l) => l.id)).toEqual([2]);
    expect(filterSubnetLabels(labels, "FLOOR").map((l) => l.id)).toEqual([1]);
  });

  it("matches networks", () => {
    expect(filterSubnetLabels(labels, "2001:DB8").map((l) => l.id)).toEqual([2]);
    expect(filterSubnetLabels(labels, "10.0.20").map((l) => l.id)).toEqual([1]);
  });
});

describe("lookupSubnet", () => {
  it("encodes the address", async () => {
    const fetchMock = vi.fn(async () => Response.json({ address: "2001:db8::1", matches: [] }));
    vi.stubGlobal("fetch", fetchMock);
    await lookupSubnet(" 2001:db8::1 ");
    const [path] = fetchMock.mock.calls[0] as unknown as [string];
    expect(path).toBe("/api/subnet-lookup?address=2001%3Adb8%3A%3A1");
  });
});
