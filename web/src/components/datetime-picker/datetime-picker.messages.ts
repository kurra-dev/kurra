import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

import type { DateTimePickerMessages } from "./datetime-picker.types";

/** The only literal in component code (CC-35): every value is UTC. */
export const UTC = "UTC";
/** The shape a person types, not copy: the field only accepts this form. */
export const FORMAT_HINT = "YYYY-MM-DD HH:mm";
export const FORMAT_HINT_DATE = "YYYY-MM-DD";

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useDatetimePickerMessages(): DateTimePickerMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo<DateTimePickerMessages>(
    () => ({
      zoneLabel: t({
        id: "datetime-picker.zone-label",
        message: "Time zone",
        comment:
          "Label of the menu that picks the time zone times are shown in.",
      }),
      zoneUtc: t({
        id: "datetime-picker.zone-utc",
        message: "UTC",
        comment:
          "Name of the UTC time zone in the time zone menu. UTC is the standard abbreviation for Coordinated Universal Time.",
      }),
      zoneLocal: (name) =>
        t({
          id: "datetime-picker.zone-local",
          message: `Local (${name})`,
          comment:
            "Time zone menu option for the browser's own time zone. The placeholder is the zone name, for example Pacific/Auckland.",
        }),
      zoneChangedAnnouncement: (zone) =>
        t({
          id: "datetime-picker.zone-changed-announcement",
          message: `Time zone changed to ${zone}`,
          comment:
            "Announced to screen readers after a different time zone is picked. The placeholder is the zone name.",
        }),
      openCalendarLabel: t({
        id: "datetime-picker.open-calendar-label",
        message: "Open calendar",
        comment: "Accessible name of the button that opens the calendar.",
      }),
      previousMonthLabel: t({
        id: "datetime-picker.previous-month-label",
        message: "Previous month",
        comment: "Accessible name of the button that shows the month before.",
      }),
      nextMonthLabel: t({
        id: "datetime-picker.next-month-label",
        message: "Next month",
        comment: "Accessible name of the button that shows the month after.",
      }),
      dialogLabel: t({
        id: "datetime-picker.dialog-label",
        message: "Choose date and time",
        comment:
          "Accessible name of the calendar popover for one date and time, and of its group of preset buttons.",
      }),
      rangeDialogLabel: t({
        id: "datetime-picker.range-dialog-label",
        message: "Choose date range",
        comment: "Accessible name of the calendar popover for a date range.",
      }),
      startLabel: t({
        id: "datetime-picker.start-label",
        message: "Start",
        comment:
          "Label of the field for the first date of a range. A noun, not a verb.",
      }),
      endLabel: t({
        id: "datetime-picker.end-label",
        message: "End",
        comment:
          "Label of the field for the last date of a range. A noun, not a verb.",
      }),
      timeLabel: t({
        id: "datetime-picker.time-label",
        message: "Time",
        comment: "Label of the field for the time of day.",
      }),
      applyLabel: t({
        id: "datetime-picker.apply-label",
        message: "Apply",
        comment:
          "Button in the calendar popover that keeps the chosen date or range. A verb.",
      }),
      cancelLabel: t({
        id: "datetime-picker.cancel-label",
        message: "Cancel",
        comment:
          "Button in the calendar popover that closes it and discards the draft.",
      }),
      presetLabel: (id) => {
        switch (id) {
          case "last-1h":
            return t({
              id: "datetime-picker.preset-last-1h",
              message: "Last hour",
              comment:
                "Preset that picks the range ending now and starting 1 hour earlier.",
            });
          case "last-24h":
            return t({
              id: "datetime-picker.preset-last-24h",
              message: "Last 24 hours",
              comment:
                "Preset that picks the range ending now and starting 24 hours earlier.",
            });
          case "last-7d":
            return t({
              id: "datetime-picker.preset-last-7d",
              message: "Last 7 days",
              comment:
                "Preset that picks the range ending now and starting 7 days earlier.",
            });
          case "last-30d":
            return t({
              id: "datetime-picker.preset-last-30d",
              message: "Last 30 days",
              comment:
                "Preset that picks the range ending now and starting 30 days earlier.",
            });
          case "custom":
            return t({
              id: "datetime-picker.preset-custom",
              message: "Custom",
              comment:
                "Preset that lets the person type or pick their own range. An adjective.",
            });
          case "in-7d":
            return t({
              id: "datetime-picker.preset-in-7d",
              message: "In 7 days",
              comment: "Preset for an expiry 7 days from now.",
            });
          case "in-30d":
            return t({
              id: "datetime-picker.preset-in-30d",
              message: "In 30 days",
              comment: "Preset for an expiry 30 days from now.",
            });
          case "in-90d":
            return t({
              id: "datetime-picker.preset-in-90d",
              message: "In 90 days",
              comment: "Preset for an expiry 90 days from now.",
            });
        }
      },
      rangeJoin: (from, to) =>
        t({
          id: "datetime-picker.range-join",
          message: `${from} to ${to}`,
          comment:
            "A range written out. Both placeholders are dates or times, for example 2026-09-29 00:00 to 2026-09-30 00:00.",
        }),
      dayLabel: (isoDate) =>
        format.dateTime(new Date(`${isoDate}T00:00:00Z`), {
          day: "numeric",
          month: "long",
          year: "numeric",
          timeZone: "UTC",
        }),
      monthHeading: (isoMonth) =>
        format.dateTime(new Date(`${isoMonth}-01T00:00:00Z`), {
          month: "long",
          year: "numeric",
          timeZone: "UTC",
        }),
      appliedAnnouncement: (summary) =>
        t({
          id: "datetime-picker.applied-announcement",
          message: `${summary} applied`,
          comment:
            "Announced to screen readers after Apply. The placeholder is the chosen date, time or range with its time zone.",
        }),
      invalidFormat: (expected) =>
        t({
          id: "datetime-picker.invalid-format",
          message: `Enter a date in the format ${expected}.`,
          comment:
            "Validation message under a date field. The placeholder is the pattern the field accepts, for example YYYY-MM-DD HH:mm, and stays as written.",
        }),
      endBeforeStart: (example, zone) =>
        t({
          id: "datetime-picker.end-before-start",
          message: `The end must be after the start. For example, ${example} ${zone}.`,
          comment:
            "Validation message when the end of a range is before its start. The first placeholder is an example date and time that would work. The second is the time zone, for example UTC.",
        }),
      endInFuture: (example, zone) =>
        t({
          id: "datetime-picker.end-in-future",
          message: `The end can't be in the future. For example, ${example} ${zone}.`,
          comment:
            "Validation message when the end of a range is later than now. The first placeholder is an example date and time that would work. The second is the time zone, for example UTC.",
        }),
      notInFuture: (example, zone) =>
        t({
          id: "datetime-picker.not-in-future",
          message: `Choose a time after now. For example, ${example} ${zone}.`,
          comment:
            "Validation message when a date that must be in the future is in the past. The first placeholder is an example date and time that would work. The second is the time zone, for example UTC.",
        }),
      beyondRetention: (days) =>
        t({
          id: "datetime-picker.beyond-retention",
          message: plural(days, {
            one: "The range can't be longer than # day.",
            other: "The range can't be longer than # days.",
          }),
          comment:
            "Validation message when a date range is longer than the allowed number of days.",
        }),
      beforeMin: (min, zone) =>
        t({
          id: "datetime-picker.before-min",
          message: `Choose a time after ${min} ${zone}.`,
          comment:
            "Validation message when the date is earlier than the earliest allowed. The first placeholder is that earliest date and time. The second is the time zone, for example UTC.",
        }),
      afterMax: (max, zone) =>
        t({
          id: "datetime-picker.after-max",
          message: `Choose a time before ${max} ${zone}.`,
          comment:
            "Validation message when the date is later than the latest allowed. The first placeholder is that latest date and time. The second is the time zone, for example UTC.",
        }),
      // Already localized by the relative time formatter.
      relativeHint: (relative) => relative,
    }),
    [t, format],
  );
}
