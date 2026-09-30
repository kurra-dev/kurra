// Time display shared by every page that shows an instant: the person's own zone in the text, UTC on demand.
// Values stay UTC instants everywhere (the API's `created_at`, a URL's `from`); only what is drawn changes.
import { EMPTY_VALUE, formatUtcTimestamp } from "@/hooks";

/** The browser's IANA zone ("Pacific/Auckland"), or "UTC" when it cannot say. */
export function browserTimeZone(): string {
  try {
    return new Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

const formatters = new Map<string, Intl.DateTimeFormat>();
function formatter(timeZone: string): Intl.DateTimeFormat {
  let f = formatters.get(timeZone);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", {
      timeZone,
      hourCycle: "h23",
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      timeZoneName: "short",
    });
    formatters.set(timeZone, f);
  }
  return f;
}

/**
 * An instant on a zone's wall clock in the audit-ledger shape, with the zone's short name:
 * `2026-09-30 01:00:07 GMT+13`. `timeZone` defaults to the browser's. Unparseable input gives the en dash (G-44).
 */
export function formatLocalTimestamp(
  input: string | number | Date,
  timeZone: string = browserTimeZone(),
): string {
  const d = input instanceof Date ? input : new Date(input);
  if (Number.isNaN(d.getTime())) return EMPTY_VALUE;
  let f: Intl.DateTimeFormat;
  try {
    f = formatter(timeZone);
  } catch {
    f = formatter("UTC");
  }
  const p: Record<string, string> = {};
  for (const part of f.formatToParts(d)) p[part.type] = part.value;
  return `${p.year}-${p.month}-${p.day} ${p.hour}:${p.minute}:${p.second} ${p.timeZoneName}`;
}

/** The same instant in UTC with its label: `2026-09-29 12:00:07 UTC`. */
export function formatUtcLabel(input: string | number | Date): string {
  const text = formatUtcTimestamp(input);
  return text === EMPTY_VALUE ? text : text.replace(/Z$/, " UTC");
}
