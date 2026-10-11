const SOON_MS = 7 * 24 * 3_600_000;

/** Expired, or expiring within a week, or neither. Status is a word beside the time, never colour alone. */
export function expiryState(
  iso: string,
  now: number,
): "expired" | "soon" | null {
  const at = Date.parse(iso);
  if (Number.isNaN(at)) return null;
  if (at <= now) return "expired";
  return at - now <= SOON_MS ? "soon" : null;
}
