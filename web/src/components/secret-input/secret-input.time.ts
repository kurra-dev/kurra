import { relativeTimeFormat } from "@/lib/i18n";

const rtf = relativeTimeFormat({ numeric: "always" });
const UNITS: readonly [Intl.RelativeTimeFormatUnit, number][] = [
  ["year", 31_536_000_000],
  ["month", 2_592_000_000],
  ["day", 86_400_000],
  ["hour", 3_600_000],
  ["minute", 60_000],
];

/** "3 days ago" from an ISO time; `justNow` under a minute; "" when unparseable (G-43). */
export function relativeAge(iso: string, now: number, justNow: string): string {
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "";
  const diff = Math.max(0, now - t);
  for (const [unit, ms] of UNITS) {
    if (diff >= ms * 0.9 || unit === "minute") {
      if (unit === "minute" && diff < 60_000) return justNow;
      return rtf.format(-Math.max(1, Math.round(diff / ms)), unit);
    }
  }
  return justNow;
}
