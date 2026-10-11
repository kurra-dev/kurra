export const ANCHOR_WIDE_FROM = 960;

/** The section whose top is closest to, and not below, the line; null when every top is below it. */
export function pickCurrentSection(
  tops: readonly { id: string; top: number }[],
  line: number,
): string | null {
  let best: { id: string; top: number } | null = null;
  for (const t of tops) {
    if (t.top <= line && (best === null || t.top >= best.top)) best = t;
  }
  return best ? best.id : null;
}
