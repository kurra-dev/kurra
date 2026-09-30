import type { StatDeltaUnit } from "./stat-tile.messages";

export type StatFormat = "count" | "percent" | "bytes";

const exactCount = new Intl.NumberFormat("en-US", { maximumFractionDigits: 0 });
const compactCount = new Intl.NumberFormat("en-US", {
  notation: "compact",
  maximumFractionDigits: 1,
});
const oneDecimal = new Intl.NumberFormat("en-US", {
  minimumFractionDigits: 1,
  maximumFractionDigits: 1,
});

const BYTE_UNITS = ["B", "KB", "MB", "GB", "TB", "PB"] as const;

function bytes(n: number): string {
  let v = Math.abs(n);
  let i = 0;
  while (v >= 1024 && i < BYTE_UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  const sign = n < 0 ? "-" : "";
  return i === 0
    ? `${sign}${exactCount.format(v)} B`
    : `${sign}${oneDecimal.format(v)} ${BYTE_UNITS[i]}`;
}

export function formatStat(
  value: number,
  format: StatFormat,
  compact: boolean,
): string {
  if (format === "percent") return `${oneDecimal.format(value)}%`;
  if (format === "bytes") return bytes(value);
  return compact ? compactCount.format(value) : exactCount.format(value);
}

/** The full figure for the tooltip (STT-01). */
export const exactStat = (value: number) => exactCount.format(value);

/** Sign (hyphen-minus, as the specimen), number and unit text of a delta. */
export function formatDelta(
  value: number,
  unit: StatDeltaUnit,
): { text: string; number: string } {
  const abs = Math.abs(value);
  const number =
    unit === "count" ? exactCount.format(abs) : oneDecimal.format(abs);
  const sign = value > 0 ? "+" : value < 0 ? "-" : "";
  const suffix = unit === "percent" ? "%" : unit === "points" ? " pts" : "";
  return { text: `${sign}${number}${suffix}`, number };
}

export function relativeAge(
  iso: string,
  now: number,
): { n: number; unit: "m" | "h" | "d" } | "now" | null {
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return null;
  const s = Math.max(0, Math.floor((now - t) / 1000));
  if (s < 60) return "now";
  if (s < 3600) return { n: Math.floor(s / 60), unit: "m" };
  if (s < 86400) return { n: Math.floor(s / 3600), unit: "h" };
  return { n: Math.floor(s / 86400), unit: "d" };
}
