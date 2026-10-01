import type { SeverityLevel } from "./severity-pill.messages";

const ALIASES: Record<string, SeverityLevel> = {
  info: "info",
  informational: "info",
  none: "info",
  negligible: "info",
  low: "low",
  minor: "low",
  moderate: "moderate",
  medium: "moderate",
  high: "high",
  important: "high",
  critical: "critical",
  severe: "critical",
};

/** The scale position of a severity string from any source: case-insensitive, with the usual aliases (medium is moderate). Unknown input is `unknown`, never guessed. */
export function severityLevel(input: string | null | undefined): SeverityLevel {
  const key = (input ?? "").trim().toLowerCase();
  return ALIASES[key] ?? "unknown";
}

/** 0 to 4: how many of the glyph's bars are filled (info and unknown draw none). */
export const SEVERITY_BARS: Record<SeverityLevel, number> = {
  unknown: 0,
  info: 0,
  low: 1,
  moderate: 2,
  high: 3,
  critical: 4,
};

/** Ordering for sorting and comparing, lowest first; unknown ranks below info. */
export const SEVERITY_RANK: Record<SeverityLevel, number> = {
  unknown: -1,
  info: 0,
  low: 1,
  moderate: 2,
  high: 3,
  critical: 4,
};
