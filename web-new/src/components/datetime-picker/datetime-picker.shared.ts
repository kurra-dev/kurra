import { useMemo } from "react";

import {
  useDatetimePickerMessages,
  FORMAT_HINT,
  FORMAT_HINT_DATE,
} from "./datetime-picker.messages";
import {
  DAY,
  fmtDateTime,
  floorMinute,
  readIso,
  toWall,
  type Limits,
  type Reason,
} from "./datetime-picker.time";
import type {
  DateTimePickerMessages,
  DateTimePickerProps,
} from "./datetime-picker.types";

const defaultNow = () => new Date();

export function useShared(
  props: Pick<
    DateTimePickerProps,
    | "messages"
    | "now"
    | "allow"
    | "min"
    | "max"
    | "maxRangeDays"
    | "granularity"
  >,
  defaultAllow: "past" | "any",
  iana = "UTC",
) {
  const {
    messages: overrides,
    now = defaultNow,
    allow,
    min,
    max,
    maxRangeDays,
    granularity,
  } = props;
  const defaults = useDatetimePickerMessages();
  const messages = useMemo<DateTimePickerMessages>(
    () => ({ ...defaults, ...overrides }),
    [defaults, overrides],
  );
  const dateOnly = granularity === "date";
  // Limits are in the zone's wall clock, like every other value the calendar sees.
  const wallOf = (iso: string | undefined) => {
    const ms = readIso(iso);
    return ms === null ? undefined : toWall(ms, iana);
  };
  const limits = (): Limits => ({
    allow: allow ?? defaultAllow,
    min: wallOf(min),
    max: wallOf(max),
    maxRangeDays,
    nowMs: toWall(now().getTime(), iana),
  });
  /** The real current instant, for presets (which are instants, not wall clocks). */
  const nowInstant = () => now().getTime();
  return { messages, dateOnly, limits, now, nowInstant };
}

/** The message for a failed check, with an example that would pass (G-68). */
export function problemMessage(
  reason: Reason,
  m: DateTimePickerMessages,
  l: Limits,
  dateOnly: boolean,
  startMs?: number,
  zoneLabel = "UTC",
): string {
  return problemText(reason, m, l, dateOnly, startMs, zoneLabel);
}

function problemText(
  reason: Reason,
  m: DateTimePickerMessages,
  l: Limits,
  dateOnly: boolean,
  startMs: number | undefined,
  zone: string,
): string {
  const now = floorMinute(l.nowMs);
  switch (reason) {
    case "format":
      return m.invalidFormat(dateOnly ? FORMAT_HINT_DATE : FORMAT_HINT);
    case "order": {
      const start = startMs ?? now - DAY;
      const example = Math.min(
        start + DAY,
        l.allow === "past" ? now : start + DAY,
      );
      return m.endBeforeStart(
        fmtDateTime(Math.max(example, start + 60_000)),
        zone,
      );
    }
    case "future":
      return m.endInFuture(fmtDateTime(now), zone);
    case "past":
      return m.notInFuture(fmtDateTime(now + DAY), zone);
    case "retention":
      return m.beyondRetention(l.maxRangeDays ?? 0);
    case "min":
      return m.beforeMin(fmtDateTime(l.min ?? 0), zone);
    case "max":
      return m.afterMax(fmtDateTime(l.max ?? 0), zone);
  }
}
