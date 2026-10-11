// Time display shared by every page that shows an instant: the person's own zone in the text, UTC on demand.
// Values stay UTC instants everywhere (the API's `created_at`, a URL's `from`); only what is drawn changes.
import { EMPTY_VALUE, formatUtcTimestamp } from "@/hooks";
import { activeLocale } from "@/lib/i18n";

/** The browser's IANA zone ("Pacific/Auckland"), or "UTC" when it cannot say. */
export function browserTimeZone(): string {
  try {
    return new Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

// Formatters follow the active locale: the numbers, the zone name, the month name and the day period.
const formatters = new Map<string, Intl.DateTimeFormat>();
function formatter(timeZone: string, locale: string): Intl.DateTimeFormat {
  const key = `${locale}|${timeZone}`;
  let f = formatters.get(key);
  if (!f) {
    f = new Intl.DateTimeFormat(locale, {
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
    formatters.set(key, f);
  }
  return f;
}

// The words of a time: the short month name and AM or PM, in the locale's own language.
const worded = new Map<string, Intl.DateTimeFormat>();
function wordedFormatter(timeZone: string, locale: string) {
  const key = `${locale}|${timeZone}`;
  let f = worded.get(key);
  if (!f) {
    f = new Intl.DateTimeFormat(locale, {
      timeZone,
      month: "short",
      hour: "numeric",
      hour12: true,
    });
    worded.set(key, f);
  }
  return f;
}

/** Ready-made patterns for `formatInstant` / `<Timestamp format>`. `z` is the zone's short name. */
export const TIME_FORMATS = {
  /** `2026-09-30 01:00:07 GMT+13` (the default) */
  datetime: "yyyy-MM-dd HH:mm:ss z",
  /** `2026-09-30 01:00 GMT+13` */
  "datetime-short": "yyyy-MM-dd HH:mm z",
  /** `2026-09-30` */
  date: "yyyy-MM-dd",
  /** `30 Sep 2026` */
  "date-long": "dd MMM yyyy",
  /** `01:00:07 GMT+13` */
  time: "HH:mm:ss z",
  /** `01:00 GMT+13` */
  "time-short": "HH:mm z",
} as const;

export type TimeFormatPreset = keyof typeof TIME_FORMATS;
/** A preset name, or a pattern: yyyy yy MMM MM dd HH hh mm ss a z; wrap literal text in [brackets]. */
export type TimeFormat = TimeFormatPreset | (string & {});

const TOKEN = /\[([^\]]*)\]|yyyy|yy|MMM|MM|dd|HH|hh|mm|ss|a|z/g;

/**
 * An instant on a zone's wall clock, drawn with a preset or a pattern (`yyyy-MM-dd`, `HH:mm:ss`, `hh:mm a`, ...).
 * Tokens: yyyy, yy, MMM (Sep), MM, dd, HH (00-23), hh (01-12), mm, ss, a (AM/PM), z (zone short name).
 * Anything else is copied as is; wrap letters you want literally in [brackets]. `timeZone` defaults to the
 * browser's. Unparseable input gives the en dash (G-44).
 */
export function formatInstant(
  input: string | number | Date,
  {
    timeZone = browserTimeZone(),
    format = "datetime",
  }: { timeZone?: string; format?: TimeFormat } = {},
): string {
  const d = input instanceof Date ? input : new Date(input);
  if (Number.isNaN(d.getTime())) return EMPTY_VALUE;
  const locale = activeLocale();
  let zone = timeZone;
  let f: Intl.DateTimeFormat;
  try {
    f = formatter(zone, locale);
  } catch {
    zone = "UTC";
    f = formatter(zone, locale);
  }
  const p: Record<string, string> = {};
  for (const part of f.formatToParts(d)) p[part.type] = part.value;
  const hour = Number(p.hour);
  // The month name and the day period are looked up only when the pattern asks for them.
  const words = (type: "month" | "dayPeriod") =>
    wordedFormatter(zone, locale)
      .formatToParts(d)
      .find((part) => part.type === type)?.value ?? "";
  const pattern =
    format in TIME_FORMATS ? TIME_FORMATS[format as TimeFormatPreset] : format;
  return pattern.replace(TOKEN, (m, literal?: string) => {
    if (literal !== undefined) return literal;
    switch (m) {
      case "yyyy":
        return p.year ?? "";
      case "yy":
        return (p.year ?? "").slice(-2);
      case "MMM":
        return words("month");
      case "MM":
        return p.month ?? "";
      case "dd":
        return p.day ?? "";
      case "HH":
        return p.hour ?? "";
      case "hh":
        return String(hour % 12 || 12).padStart(2, "0");
      case "mm":
        return p.minute ?? "";
      case "ss":
        return p.second ?? "";
      case "a":
        return words("dayPeriod");
      default:
        return p.timeZoneName ?? "";
    }
  });
}

/** The default audit-ledger shape, `2026-09-30 01:00:07 GMT+13`; see `formatInstant` for other shapes. */
export function formatLocalTimestamp(
  input: string | number | Date,
  timeZone: string = browserTimeZone(),
): string {
  return formatInstant(input, { timeZone });
}

/** The same instant in UTC with its label: `2026-09-29 12:00:07 UTC`. */
export function formatUtcLabel(input: string | number | Date): string {
  const text = formatUtcTimestamp(input);
  return text === EMPTY_VALUE ? text : text.replace(/Z$/, " UTC");
}
