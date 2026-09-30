import { useCoarsePointer } from "./media";
import { useElementContainerWidth } from "./use-container-width";

export type Presentation = "popper" | "sheet";

/** Content-box width of `vp` below which an anchored overlay becomes a sheet (cq-sm, R-01). */
export const SHEET_UNDER_PX = 480;

/**
 * R-01: `'sheet'` on a coarse pointer OR when the nearest `vp` container is under 480px,
 * else `'popper'`. Pass the trigger or anchor element so the container can be found;
 * without one, or with no `vp` above it, the widest tier applies (`'popper'` on a fine pointer).
 * A behavior switch under CC-33; no CSS fallback is possible.
 */
export function usePresentation(
  anchor?: Element | null,
  container = "vp",
): Presentation {
  const coarse = useCoarsePointer();
  const width = useElementContainerWidth(anchor ?? null, container);
  if (coarse) return "sheet";
  return width !== null && width < SHEET_UNDER_PX ? "sheet" : "popper";
}
