import { useMemo } from "react";

import {
  datetimePickerMessages,
  FORMAT_HINT,
  FORMAT_HINT_DATE,
} from "./datetime-picker.messages";
import {
  DAY,
  fmtDateTime,
  floorMinute,
  readIso,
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
  const messages = useMemo<DateTimePickerMessages>(
    () => ({ ...datetimePickerMessages, ...overrides }),
    [overrides],
  );
  const dateOnly = granularity === "date";
  const limits = (): Limits => ({
    allow: allow ?? defaultAllow,
    min: readIso(min) ?? undefined,
    max: readIso(max) ?? undefined,
    maxRangeDays,
    nowMs: now().getTime(),
  });
  return { messages, dateOnly, limits, now };
}

/** The message for a failed check, with an example that would pass (G-68). */
export function problemMessage(
  reason: Reason,
  m: DateTimePickerMessages,
  l: Limits,
  dateOnly: boolean,
  startMs?: number,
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
      return m.endBeforeStart(fmtDateTime(Math.max(example, start + 60_000)));
    }
    case "future":
      return m.endInFuture(fmtDateTime(now));
    case "past":
      return m.notInFuture(fmtDateTime(now + DAY));
    case "retention":
      return m.beyondRetention(l.maxRangeDays ?? 0);
    case "min":
      return m.beforeMin(fmtDateTime(l.min ?? 0));
    case "max":
      return m.afterMax(fmtDateTime(l.max ?? 0));
  }
}
