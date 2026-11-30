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

/** Formats a time (Unix ms) in a time zone, with seconds only if needed. */
export function formatTime(ms: number, timeZone?: string, withDate = true): string {
  const opts: Intl.DateTimeFormatOptions = { hour: "2-digit", minute: "2-digit", timeZone };
  if (new Date(ms).getUTCSeconds() !== 0) {
    opts.second = "2-digit";
  }
  if (withDate) {
    opts.month = "short";
    opts.day = "numeric";
  }
  return new Intl.DateTimeFormat(undefined, opts).format(new Date(ms));
}

/** Returns the wall-clock fields of a time in a time zone, as if it were UTC. */
function wallClockMs(ms: number, timeZone: string): number {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone,
    hourCycle: "h23",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).formatToParts(new Date(ms));
  const get = (t: string) => Number(parts.find((p) => p.type === t)?.value ?? 0);
  return Date.UTC(
    get("year"),
    get("month") - 1,
    get("day"),
    get("hour"),
    get("minute"),
    get("second"),
  );
}

/** Formats a time for a datetime-local input, as wall-clock time in timeZone. */
export function toZonedInput(ms: number, timeZone: string): string {
  return new Date(wallClockMs(ms, timeZone)).toISOString().slice(0, 16);
}

/**
 * Reads a datetime-local input's value as wall-clock time in timeZone and
 * returns the time it means (Unix ms), or NaN if it is invalid.
 */
export function fromZonedInput(value: string, timeZone: string): number {
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(value)) {
    return Number.NaN;
  }
  const guess = Date.parse(`${value}:00Z`);
  if (Number.isNaN(guess)) {
    return Number.NaN;
  }
  // The zone's offset at the guess, then again at the result, which
  // differs only around a daylight saving change.
  let ms = guess - (wallClockMs(guess, timeZone) - guess);
  ms = guess - (wallClockMs(ms, timeZone) - ms);
  return ms;
}
