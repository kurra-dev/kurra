// Default English copy (CC-36).
export type StatDeltaUnit = "percent" | "points" | "count";

export type StatTileMessages = {
  errorMessage: string;
  retryLabel: string;
  deltaLabel: (d: {
    direction: "up" | "down";
    value: string;
    unit: StatDeltaUnit;
    period: string;
  }) => string;
  deltaFlat: (d: {
    value: string;
    unit: StatDeltaUnit;
    period: string;
  }) => string;
  updated: (relative: string) => string;
  justNow: string;
  ago: (n: number, unit: "m" | "h" | "d") => string;
  exactValue: (formatted: string) => string;
};

const unitWord = (unit: StatDeltaUnit) =>
  unit === "percent" ? " percent" : unit === "points" ? " points" : "";
const spokenPeriod = (period: string) => period.replace(/^vs\b/, "versus");

export const statTileMessages: StatTileMessages = {
  errorMessage: "Couldn't load",
  retryLabel: "Retry",
  deltaLabel: ({ direction, value, unit, period }) =>
    `${direction} ${value}${unitWord(unit)} ${spokenPeriod(period)}`,
  deltaFlat: ({ value, unit, period }) =>
    `no change, ${value}${unitWord(unit)} ${spokenPeriod(period)}`,
  updated: (relative) => `Updated ${relative}`,
  justNow: "just now",
  ago: (n, unit) => `${n}${unit} ago`,
  exactValue: (formatted) => formatted,
};
