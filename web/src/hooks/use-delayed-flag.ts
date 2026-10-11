import { useEffect, useRef, useState } from "react";

/** G-62: nothing is shown before this many ms of pending work. */
export const LOADING_DELAY_MS = 300;
/** G-62: once shown, a busy indicator stays at least this long. */
export const LOADING_MIN_MS = 500;

export type DelayedFlagOptions = { delay?: number; min?: number };

/**
 * Flag that follows `active` with the loading rules of G-62 and CC-42:
 * false until `active` has held for `delay` ms; once true, stays true for at
 * least `min` ms. An `active` that falls before `delay` never shows.
 */
export function useDelayedFlag(
  active: boolean,
  { delay = LOADING_DELAY_MS, min = LOADING_MIN_MS }: DelayedFlagOptions = {},
): boolean {
  const [shown, setShown] = useState(false);
  const shownAt = useRef(0);

  useEffect(() => {
    if (active) {
      if (shown) return;
      const t = setTimeout(() => {
        shownAt.current = Date.now();
        setShown(true);
      }, delay);
      return () => clearTimeout(t);
    }
    if (shown) {
      const remaining = Math.max(0, min - (Date.now() - shownAt.current));
      const t = setTimeout(() => setShown(false), remaining);
      return () => clearTimeout(t);
    }
    return;
  }, [active, shown, delay, min]);

  return shown;
}
