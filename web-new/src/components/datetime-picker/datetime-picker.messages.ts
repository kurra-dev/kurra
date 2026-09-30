import type {
  DateTimePickerMessages,
  DateTimePresetId,
} from "./datetime-picker.types";

/** The only literal in component code (CC-35): every value is UTC. */
export const UTC = "UTC";
export const FORMAT_HINT = "YYYY-MM-DD HH:mm";
export const FORMAT_HINT_DATE = "YYYY-MM-DD";

const PRESET: Record<DateTimePresetId, string> = {
  "last-1h": "Last 1 hour",
  "last-24h": "Last 24 hours",
  "last-7d": "Last 7 days",
  "last-30d": "Last 30 days",
  custom: "Custom",
  "in-7d": "In 7 days",
  "in-30d": "In 30 days",
  "in-90d": "In 90 days",
};

const dayFormat = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "long",
  year: "numeric",
  timeZone: "UTC",
});
const monthFormat = new Intl.DateTimeFormat("en-GB", {
  month: "long",
  year: "numeric",
  timeZone: "UTC",
});

export const datetimePickerMessages: DateTimePickerMessages = {
  zoneLabel: "Time zone",
  zoneUtc: "UTC",
  zoneLocal: (name) => `Local (${name})`,
  zoneChangedAnnouncement: (zone) => `Time zone ${zone}`,
  openCalendarLabel: "Open calendar",
  previousMonthLabel: "Previous month",
  nextMonthLabel: "Next month",
  dialogLabel: "Choose date and time",
  rangeDialogLabel: "Choose date range",
  startLabel: "Start",
  endLabel: "End",
  timeLabel: "Time",
  applyLabel: "Apply",
  cancelLabel: "Cancel",
  presetLabel: (id) => PRESET[id],
  rangeJoin: (from, to) => `${from} to ${to}`,
  dayLabel: (isoDate) => dayFormat.format(new Date(`${isoDate}T00:00:00Z`)),
  monthHeading: (isoMonth) =>
    monthFormat.format(new Date(`${isoMonth}-01T00:00:00Z`)),
  appliedAnnouncement: (summary) => `${summary} applied`,
  invalidFormat: (expected) => `Enter a date as ${expected}.`,
  endBeforeStart: (example) =>
    `End must be after start. Try ${example} ${UTC}.`,
  endInFuture: (example) =>
    `End can't be in the future. Try ${example} ${UTC}.`,
  notInFuture: (example) => `Choose a time after now. Try ${example} ${UTC}.`,
  beyondRetention: (days) => `Range can't exceed ${days} days.`,
  beforeMin: (min) => `Choose a time after ${min} ${UTC}.`,
  afterMax: (max) => `Choose a time before ${max} ${UTC}.`,
  relativeHint: (relative) => relative,
};
