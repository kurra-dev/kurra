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
const shortDay = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  timeZone: "UTC",
});
export const fmtShortDay = (ms: number) => shortDay.format(new Date(ms));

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
