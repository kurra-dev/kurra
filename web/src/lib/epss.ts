// Pure logic for exploit-likelihood (EPSS) readings. The server decides the tier from the score; everything here
// derives what to show from that, so a number can never contradict its tier. Copy lives in epss.messages.ts.
import { severityLevel } from "@/components/severity-pill";

export type EpssTier = "very_high" | "high" | "moderate" | "low" | "very_low";

/** The shape the API sends for an advisory's reading (probability and percentile are 0 to 1). */
export interface EpssReading {
  cve: string;
  probability: number;
  percentile: number;
  tier: EpssTier;
  score_date: string;
}

/** Most likely first. */
export const EPSS_TIERS: readonly EpssTier[] = [
  "very_high",
  "high",
  "moderate",
  "low",
  "very_low",
];

/** Whole percent a tier covers, so a shown number always agrees with the tier it sits under. */
const TIER_PERCENT: Record<EpssTier, readonly [min: number, max: number]> = {
  very_high: [90, 100],
  high: [50, 89],
  moderate: [20, 49],
  low: [5, 19],
  very_low: [0, 4],
};

/** Past this the number is shown as "over 99%": rounding a near-certainty up to 100% would overstate it. */
const OVER_99 = 0.995;

// toFixed first: 0.57 * 100 is 56.99999999999999, which a bare floor reads as 56.
const wholePercent = (p: number): number =>
  Math.floor(Number((p * 100).toFixed(6)));

/** The whole-number percent for a probability, clamped into the tier's own range. */
export function displayPercent(p: number, tier: EpssTier): number {
  const [min, max] = TIER_PERCENT[tier];
  return Math.min(max, Math.max(min, wholePercent(p)));
}

export type PercentReading =
  { kind: "percent"; value: number } | { kind: "over99" } | { kind: "under1" };

/** How to word a probability: a number, "over 99%", or "less than 1%" (never a bare 0%). */
export function probabilityReading(p: number, tier: EpssTier): PercentReading {
  if (p < 0.01) return { kind: "under1" };
  const value = displayPercent(p, tier);
  if (p >= OVER_99 && value >= 99) return { kind: "over99" };
  return { kind: "percent", value };
}

export type PercentileReading =
  | { kind: "least-likely" }
  | { kind: "at-least"; value: number }
  | { kind: "more-than"; value: number };

/**
 * The percentile is the share of tracked CVEs with an equal or lower score, so the first percentile can only claim
 * "at least as likely as" and below it the CVE is among the least likely, never "more likely than 0%".
 */
export function percentileReading(percentile: number): PercentileReading {
  const value = Math.min(99, wholePercent(percentile));
  if (value < 1) return { kind: "least-likely" };
  if (value === 1) return { kind: "at-least", value };
  return { kind: "more-than", value };
}

/** The two highest tiers: the ones worth surfacing in a summary. */
export const isElevated = (tier: EpssTier | undefined): boolean =>
  tier === "very_high" || tier === "high";

export type PatchPriority =
  "patch_first" | "likely_limited" | "severe_unlikely" | "low";

/**
 * Severity says how bad, the tier says how likely. Impact is high for high and critical severity; an unscored
 * advisory or an unrecognised severity gets no line rather than a guess. A CVE CISA lists as exploited in the wild is
 * a fact, not an estimate, so it is "patch first" whatever the severity or tier, and even with no score at all.
 */
export function patchPriority(
  severity: string | null | undefined,
  tier: EpssTier | null | undefined,
  kev = false,
): PatchPriority | null {
  if (kev) return "patch_first";
  const level = severityLevel(severity);
  if (!tier || level === "unknown") return null;
  const severe = level === "high" || level === "critical";
  const likely = isElevated(tier);
  if (likely) return severe ? "patch_first" : "likely_limited";
  return severe ? "severe_unlikely" : "low";
}

/** Ascending probability; unscored readings compare as equal so the caller can place them. */
export const compareProbability = (
  a: EpssReading | undefined,
  b: EpssReading | undefined,
): number => (a && b ? a.probability - b.probability : 0);

/** Scores older than this get a "may be out of date" note. */
export const EPSS_STALE_DAYS = 3;

/** True when an ISO date or timestamp is more than `EPSS_STALE_DAYS` before `now`. An unparseable value is stale. */
export function isStale(iso: string, now: number = Date.now()): boolean {
  const at = Date.parse(iso);
  if (Number.isNaN(at)) return true;
  return now - at > EPSS_STALE_DAYS * 24 * 60 * 60 * 1000;
}
