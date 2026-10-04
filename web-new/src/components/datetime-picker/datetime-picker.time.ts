import { dateTimeFormat } from "@/lib/i18n";

import type {
  DateTimeInvalid,
  DateTimePresetId,
  DateTimeRange,
  UtcTimestamp,
} from "./datetime-picker.types";

export const MINUTE = 60_000;
export const HOUR = 60 * MINUTE;
export const DAY = 24 * HOUR;

const pad = (n: number) => String(n).padStart(2, "0");

export const floorMinute = (ms: number) => Math.floor(ms / MINUTE) * MINUTE;
export const startOfDay = (ms: number) => Math.floor(ms / DAY) * DAY;

/** YYYY-MM-DD in UTC. */
export function fmtDate(ms: number): string {
  const d = new Date(ms);
  return `${String(d.getUTCFullYear()).padStart(4, "0")}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`;
}
/** HH:mm in UTC, 24-hour, no seconds (DTP-11). */
export function fmtTime(ms: number): string {
  const d = new Date(ms);
  return `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`;
}
export const fmtDateTime = (ms: number) => `${fmtDate(ms)} ${fmtTime(ms)}`;
/** MM-DD in UTC. */
export const fmtMonthDay = (ms: number) => fmtDate(ms).slice(5);
const shortDay = dateTimeFormat({
  month: "short",
  day: "numeric",
  timeZone: "UTC",
});
export const fmtShortDay = (ms: number) => shortDay.format(ms);

/** Parses an ISO instant; null when absent or not a real instant. */
export function readIso(iso: UtcTimestamp | null | undefined): number | null {
  if (!iso) return null;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? null : ms;
}
export const toIso = (ms: number): UtcTimestamp => new Date(ms).toISOString();

/** `YYYY-MM-DD`, then optionally ` HH:mm` (or `T`). A date alone means 00:00. Null when not a real UTC moment. */
export function parseDateTime(text: string, dateOnly: boolean): number | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})(?:[ T](\d{2}):(\d{2}))?$/.exec(
    text.trim(),
  );
  if (!m) return null;
  if (dateOnly && m[4] !== undefined) return null;
  const [y, mo, d, h, mi] = [m[1], m[2], m[3], m[4] ?? "0", m[5] ?? "0"].map(
    Number,
  ) as [number, number, number, number, number];
  if (h > 23 || mi > 59) return null;
  const ms = Date.UTC(y, mo - 1, d, h, mi);
  const back = new Date(ms);
  if (
    back.getUTCFullYear() !== y ||
    back.getUTCMonth() !== mo - 1 ||
    back.getUTCDate() !== d
  ) {
    return null;
  }
  return ms;
}

/** `HH:mm` to minutes since midnight, or null. */
export function parseTime(text: string): number | null {
  const m = /^(\d{2}):(\d{2})$/.exec(text.trim());
  if (!m) return null;
  const h = Number(m[1]);
  const mi = Number(m[2]);
  return h > 23 || mi > 59 ? null : h * 60 + mi;
}

const RANGE_SPAN: Partial<Record<DateTimePresetId, number>> = {
  "last-1h": HOUR,
  "last-24h": DAY,
  "last-7d": 7 * DAY,
  "last-30d": 30 * DAY,
};
const AHEAD_SPAN: Partial<Record<DateTimePresetId, number>> = {
  "in-7d": 7 * DAY,
  "in-30d": 30 * DAY,
  "in-90d": 90 * DAY,
};

export function presetRange(
  id: DateTimePresetId,
  nowMs: number,
): DateTimeRange | null {
  const span = RANGE_SPAN[id];
  if (span === undefined) return null;
  const to = floorMinute(nowMs);
  return { from: toIso(to - span), to: toIso(to) };
}
export function presetInstant(
  id: DateTimePresetId,
  nowMs: number,
): UtcTimestamp | null {
  const span = AHEAD_SPAN[id];
  return span === undefined ? null : toIso(floorMinute(nowMs) + span);
}

export type Limits = {
  allow: "past" | "future" | "any";
  min?: number;
  max?: number;
  maxRangeDays?: number;
  nowMs: number;
};

/** A day (UTC midnight) no instant of which is allowed. Blocked days stay in the grid (DTP-08). */
export function dayBlocked(dayMs: number, l: Limits): boolean {
  const end = dayMs + DAY - MINUTE;
  if (l.allow === "past" && dayMs > l.nowMs) return true;
  if (l.allow === "future" && end < l.nowMs) return true;
  if (l.min !== undefined && end < l.min) return true;
  if (l.max !== undefined && dayMs > l.max) return true;
  return false;
}

export type Reason = DateTimeInvalid["reason"];

/** One instant against allow, min and max. */
export function instantProblem(ms: number, l: Limits): Reason | null {
  if (l.allow === "past" && ms > l.nowMs) return "future";
  if (l.allow === "future" && ms <= l.nowMs) return "past";
  if (l.min !== undefined && ms < l.min) return "min";
  if (l.max !== undefined && ms > l.max) return "max";
  return null;
}

/** A range: order, then each end, then the retention span (DTP-05). */
export function rangeProblem(
  from: number,
  to: number,
  l: Limits,
): Reason | null {
  if (to <= from) return "order";
  const end = instantProblem(to, l);
  if (end) return end;
  const start = instantProblem(from, l);
  if (start) return start;
  if (l.maxRangeDays !== undefined && to - from > l.maxRangeDays * DAY)
    return "retention";
  return null;
}

// Time zones. The picker keeps every value as a UTC instant and does its calendar arithmetic on a "wall clock
// proxy": an instant shifted by the zone's offset, so the UTC-based formatters, parsers and calendar below read
// the wall clock of the chosen zone. `toWall` and `fromWall` are the only two crossings.

/** The zone the picker uses when none is chosen. */
export const UTC_ZONE = "utc";
export const LOCAL_ZONE = "local";

/** "utc" and "local" are ids of their own; anything else is an IANA name. An unknown name falls back to UTC. */
export function resolveZone(zone: string | undefined): string {
  if (zone === undefined || zone === UTC_ZONE) return "UTC";
  const iana =
    zone === LOCAL_ZONE
      ? new Intl.DateTimeFormat().resolvedOptions().timeZone
      : zone;
  try {
    new Intl.DateTimeFormat("en-US", { timeZone: iana });
    return iana;
  } catch {
    return "UTC";
  }
}

const formatters = new Map<string, Intl.DateTimeFormat>();
function partsFormatter(iana: string): Intl.DateTimeFormat {
  let f = formatters.get(iana);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", {
      timeZone: iana,
      hourCycle: "h23",
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
      second: "numeric",
    });
    formatters.set(iana, f);
  }
  return f;
}

/** The zone's offset from UTC at an instant, in ms (positive east of Greenwich). */
export function zoneOffset(instant: number, iana: string): number {
  if (iana === "UTC") return 0;
  const parts: Record<string, number> = {};
  for (const p of partsFormatter(iana).formatToParts(new Date(instant))) {
    if (p.type !== "literal") parts[p.type] = Number(p.value);
  }
  const wall = Date.UTC(
    parts.year as number,
    (parts.month as number) - 1,
    parts.day as number,
    parts.hour as number,
    parts.minute as number,
    parts.second as number,
  );
  return wall - Math.floor(instant / 1000) * 1000;
}

/** An instant as the wall clock of the zone, read through the UTC accessors. */
export const toWall = (instant: number, iana: string) =>
  instant + zoneOffset(instant, iana);

/** The instant at which the zone's wall clock reads `wall` (the later one in a repeated hour, the shifted one in a gap). */
export function fromWall(wall: number, iana: string): number {
  if (iana === "UTC") return wall;
  let guess = wall - zoneOffset(wall, iana);
  guess = wall - zoneOffset(guess, iana);
  return guess;
}

const shortNames = new Map<string, Intl.DateTimeFormat>();
/** The zone's short name at an instant: "UTC", "PST", "GMT+13". */
export function zoneShortName(instant: number, iana: string): string {
  if (iana === "UTC") return "UTC";
  let f = shortNames.get(iana);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", {
      timeZone: iana,
      timeZoneName: "short",
    });
    shortNames.set(iana, f);
  }
  return (
    f.formatToParts(new Date(instant)).find((p) => p.type === "timeZoneName")
      ?.value ?? iana
  );
}

/** Every IANA zone the runtime knows, when it can list them. */
export function supportedZones(): string[] {
  const list = (
    Intl as unknown as { supportedValuesOf?: (key: string) => string[] }
  ).supportedValuesOf;
  try {
    return list ? list("timeZone") : [];
  } catch {
    return [];
  }
}

/** The choices a zone control offers by default: Local, UTC, then every IANA zone. */
export function timeZoneChoices(): string[] {
  return [LOCAL_ZONE, UTC_ZONE, ...supportedZones().filter((z) => z !== "UTC")];
}
