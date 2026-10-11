export type QuotaState = "ok" | "warn" | "over";

/** Floor of the true percent, tolerant of float error (0.29 * 100 is 28.999...). */
export function floorPercent(part: number, whole: number): number {
  if (!(whole > 0)) return part > 0 ? 100 : 0;
  return Math.floor((Math.max(part, 0) * 100) / whole + 1e-9);
}

export function quotaState(percent: number): QuotaState {
  return percent >= 100 ? "over" : percent >= 80 ? "warn" : "ok";
}

/** Fill ratio 0..1, capped so Radix never sees a value above max. */
export function fillRatio(part: number, whole: number): number {
  if (!(whole > 0)) return part > 0 ? 1 : 0;
  return Math.min(Math.max(part, 0) / whole, 1);
}
