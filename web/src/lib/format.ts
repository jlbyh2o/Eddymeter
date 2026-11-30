/** What a report measures (see internal/explore). */
export type Metric = "bps" | "bytes" | "packets" | "flows";

export const METRICS: { value: Metric; label: string }[] = [
  { value: "bps", label: "Bits per second" },
  { value: "bytes", label: "Bytes" },
  { value: "packets", label: "Packets" },
  { value: "flows", label: "Flows" },
];

const SI_PREFIXES = ["", "k", "M", "G", "T", "P", "E"];

/**
 * Formats a value with an SI prefix (powers of 1000) and up to three
 * significant digits: 1234567 -> "1.23 M".
 */
export function formatSI(value: number, unit = ""): string {
  if (!Number.isFinite(value)) {
    return `– ${unit}`.trim();
  }
  const sign = value < 0 ? "-" : "";
  let v = Math.abs(value);
  let i = 0;
  while (v >= 999.5 && i < SI_PREFIXES.length - 1) {
    v /= 1000;
    i++;
  }
  let digits = 0;
  if (i > 0 || v < 100) {
    digits = v < 10 ? 2 : v < 100 ? 1 : 0;
  }
  if (Number.isInteger(v) && i === 0) {
    digits = 0;
  }
  const text = v.toFixed(digits);
  return `${sign}${text} ${SI_PREFIXES[i]}${unit}`.trim();
}

/** Formats a rate in bits per second: "12.5 Mb/s". */
export function formatBits(bps: number): string {
  return formatSI(bps, "b/s");
}

/** Formats a byte count: "1.20 GB". */
export function formatBytes(bytes: number): string {
  return formatSI(bytes, "B");
}

/** Formats a metric value with its unit. */
export function formatMetric(metric: Metric, value: number): string {
  switch (metric) {
    case "bps":
      return formatBits(value);
    case "bytes":
      return formatBytes(value);
    case "packets":
      return value < 1000 ? `${Math.round(value)} packets` : formatSI(value, "packets");
    case "flows":
      return value < 1000 ? `${Math.round(value)} flows` : formatSI(value, "flows");
  }
}

/** Formats a percentage: "42.1%", "<0.1%". */
export function formatPercent(p: number): string {
  if (p > 0 && p < 0.1) {
    return "<0.1%";
  }
  return `${p.toFixed(1)}%`;
}

/** Formats a time in the browser's time zone, with seconds only if needed. */
export function formatTime(ms: number, withDate = true): string {
  const d = new Date(ms);
  const opts: Intl.DateTimeFormatOptions = { hour: "2-digit", minute: "2-digit" };
  if (d.getSeconds() !== 0) {
    opts.second = "2-digit";
  }
  if (withDate) {
    opts.month = "short";
    opts.day = "numeric";
  }
  return d.toLocaleString(undefined, opts);
}
