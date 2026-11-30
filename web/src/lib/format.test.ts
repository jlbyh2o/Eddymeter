import { describe, expect, it } from "vitest";
import { formatBits, formatBytes, formatMetric, formatPercent, formatSI } from "./format";

describe("formatSI", () => {
  it("uses SI prefixes with three significant digits", () => {
    expect(formatSI(0)).toBe("0");
    expect(formatSI(999)).toBe("999");
    expect(formatSI(1000)).toBe("1.00 k");
    expect(formatSI(1234567)).toBe("1.23 M");
    expect(formatSI(12_345_678)).toBe("12.3 M");
    expect(formatSI(123_456_789)).toBe("123 M");
    expect(formatSI(999_600)).toBe("1.00 M");
    expect(formatSI(2.5e12)).toBe("2.50 T");
    expect(formatSI(12.5)).toBe("12.5");
    expect(formatSI(-1500)).toBe("-1.50 k");
    expect(formatSI(Number.NaN, "B")).toBe("– B");
  });

  it("formats rates and sizes", () => {
    expect(formatBits(12_500_000)).toBe("12.5 Mb/s");
    expect(formatBits(800)).toBe("800 b/s");
    expect(formatBytes(1_200_000_000)).toBe("1.20 GB");
    expect(formatBytes(512)).toBe("512 B");
  });

  it("formats each metric", () => {
    expect(formatMetric("bps", 1e9)).toBe("1.00 Gb/s");
    expect(formatMetric("bytes", 3e6)).toBe("3.00 MB");
    expect(formatMetric("packets", 42)).toBe("42 packets");
    expect(formatMetric("packets", 4200)).toBe("4.20 kpackets");
    expect(formatMetric("flows", 7)).toBe("7 flows");
  });

  it("formats percentages", () => {
    expect(formatPercent(42.123)).toBe("42.1%");
    expect(formatPercent(0.04)).toBe("<0.1%");
    expect(formatPercent(0)).toBe("0.0%");
  });
});
