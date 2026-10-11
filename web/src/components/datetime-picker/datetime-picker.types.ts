import type { ComponentProps, ReactNode, Ref } from "react";

import type { AccessibleName } from "@/lib/types";

/** ISO 8601 UTC with a Z, for example "2026-09-29T00:00:00.000Z". */
export type UtcTimestamp = string;
export type DateTimeRange = {
  from: UtcTimestamp | null;
  to: UtcTimestamp | null;
};
export type DateTimeRangePresetId =
  "last-1h" | "last-24h" | "last-7d" | "last-30d" | "custom";
export type DateTimeExpiryPresetId = "in-7d" | "in-30d" | "in-90d";
export type DateTimePresetId = DateTimeRangePresetId | DateTimeExpiryPresetId;

export type DateTimeInvalid = {
  target: "single" | "start" | "end";
  text: string;
  reason: "format" | "order" | "future" | "past" | "retention" | "min" | "max";
  message: string;
};

/** "utc", "local" (the browser's zone) or an IANA name such as "Pacific/Auckland". */
export type DateTimeZone = string;

export type DateTimePickerMessages = {
  zoneLabel: string;
  zoneUtc: string;
  zoneLocal: (name: string) => string;
  zoneChangedAnnouncement: (zone: string) => string;
  openCalendarLabel: string;
  previousMonthLabel: string;
  nextMonthLabel: string;
  dialogLabel: string;
  rangeDialogLabel: string;
  startLabel: string;
  endLabel: string;
  timeLabel: string;
  applyLabel: string;
  cancelLabel: string;
  presetLabel: (id: DateTimePresetId) => string;
  rangeJoin: (from: string, to: string) => string;
  dayLabel: (isoDate: string) => string;
  monthHeading: (isoMonth: string) => string;
  appliedAnnouncement: (summary: string) => string;
  invalidFormat: (expected: string) => string;
  /** `example` is a date and time that would pass; `zone` is the zone's short name, for example "UTC". */
  endBeforeStart: (example: string, zone: string) => string;
  endInFuture: (example: string, zone: string) => string;
  notInFuture: (example: string, zone: string) => string;
  beyondRetention: (days: number) => string;
  beforeMin: (min: string, zone: string) => string;
  afterMax: (max: string, zone: string) => string;
  relativeHint: (relative: string) => string;
};

type DateTimePickerCommon = Omit<
  ComponentProps<"div">,
  | "defaultValue"
  | "onChange"
  | "children"
  | "role"
  | "ref"
  | "onBlur"
  | "onFocus"
  | "onKeyDown"
  | "aria-label"
  | "aria-labelledby"
> & {
  /** Reaches the input (single) or the trigger button (range). */
  ref?: Ref<HTMLInputElement | HTMLButtonElement>;
  onBlur?: (event: React.FocusEvent<HTMLElement>) => void;
  onFocus?: (event: React.FocusEvent<HTMLElement>) => void;
  onKeyDown?: (event: React.KeyboardEvent<HTMLElement>) => void;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  preset?: DateTimePresetId | null;
  defaultPreset?: DateTimePresetId | null;
  onPresetChange?: (preset: DateTimePresetId | null) => void;
  presets?: readonly DateTimePresetId[];
  onInvalidInput?: (info: DateTimeInvalid) => void;
  /**
   * The zone the calendar, the typed fields and the trigger text are read and written in. Values stay UTC instants
   * whatever the zone. Controlled with `onTimeZoneChange`, or uncontrolled with `defaultTimeZone`; "utc" when neither.
   */
  timeZone?: DateTimeZone;
  defaultTimeZone?: DateTimeZone;
  onTimeZoneChange?: (zone: DateTimeZone) => void;
  /** The zones the popover offers ("utc", "local", IANA names). Without it there is no zone control. */
  timeZones?: readonly DateTimeZone[];
  allow?: "past" | "future" | "any";
  min?: UtcTimestamp;
  max?: UtcTimestamp;
  maxRangeDays?: number;
  granularity?: "datetime" | "date";
  now?: () => Date;
  invalid?: boolean;
  disabled?: boolean;
  required?: boolean;
  form?: string;
  unavailable?: { reason: ReactNode };
  messages?: Partial<DateTimePickerMessages>;
} & (AccessibleName | { "aria-label"?: never; "aria-labelledby"?: never });

export type DateTimePickerProps = DateTimePickerCommon &
  (
    | {
        variant?: "single";
        value?: UtcTimestamp | null;
        defaultValue?: UtcTimestamp | null;
        onValueChange?: (value: UtcTimestamp | null) => void;
        name?: string;
        relativeHint?: boolean;
      }
    | {
        variant: "range";
        value?: DateTimeRange;
        defaultValue?: DateTimeRange;
        onValueChange?: (value: DateTimeRange) => void;
        name?: { from: string; to: string };
        relativeHint?: never;
      }
  );
