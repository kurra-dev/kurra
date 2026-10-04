import { dateTimeFormat } from "@/lib/i18n";

import type { TimelineMessages } from "./timeline.messages";

const dayThisYear = dateTimeFormat({
  month: "short",
  day: "numeric",
  timeZone: "UTC",
});
const dayOtherYear = dateTimeFormat({
  month: "short",
  day: "numeric",
  year: "numeric",
  timeZone: "UTC",
});

const DAY_MS = 86_400_000;

/** UTC day key `2026-09-29`, or "" for an unparseable time. */
export function dayKey(time: string | number): string {
  const d = new Date(time);
  return Number.isNaN(d.getTime()) ? "" : d.toISOString().slice(0, 10);
}

/** Relative age with minute granularity, rounded to the nearest unit. */
export function relativeTime(
  time: string,
  now: number,
  m: Pick<TimelineMessages, "justNow" | "ago">,
): string {
  const t = new Date(time).getTime();
  if (Number.isNaN(t)) return "";
  const diff = now - t;
  const minutes = Math.round(diff / 60_000);
  if (minutes < 1) return m.justNow;
  const hours = Math.round(diff / 3_600_000);
  if (hours < 1) return m.ago(minutes, "m");
  if (hours < 24) return m.ago(hours, "h");
  return m.ago(Math.max(1, Math.round(diff / DAY_MS)), "d");
}

/** Today, Yesterday, then "Sep 23" (with the year when it is not this year), all in UTC. */
export function dayLabel(
  key: string,
  now: number,
  m: Pick<TimelineMessages, "today" | "yesterday">,
): string {
  const today = dayKey(now);
  if (key === today) return m.today;
  if (key === dayKey(now - DAY_MS)) return m.yesterday;
  const d = new Date(`${key}T00:00:00Z`);
  if (Number.isNaN(d.getTime())) return key;
  const sameYear = key.slice(0, 4) === today.slice(0, 4);
  return (sameYear ? dayThisYear : dayOtherYear).format(d);
}
