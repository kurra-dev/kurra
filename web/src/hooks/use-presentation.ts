import { useCoarsePointer } from "./media";
import { useElementContainerWidth } from "./use-container-width";

export type Presentation = "popper" | "sheet";

/** Content-box width of `vp` below which an anchored overlay becomes a sheet (cq-sm, R-01). */
export const SHEET_UNDER_PX = 480;

/**
 * R-01: `'sheet'` on a coarse pointer OR when the page `vp` container is under 480px,
 * else `'popper'`. The page container is the OUTERMOST `vp` above the anchor (the overlay
 * root), never a drawer, dialog or panel body that declares its own nested `vp`: a popup
 * inside a narrow panel stays anchored. Pass the trigger or anchor element so the container
 * can be found; without one, or with no `vp` above it, the widest tier applies.
 * A behavior switch under CC-33; no CSS fallback is possible.
 */
export function usePresentation(
  anchor?: Element | null,
  container = "vp",
): Presentation {
  const coarse = useCoarsePointer();
  const width = useElementContainerWidth(anchor ?? null, container, true);
  if (coarse) return "sheet";
  return width !== null && width < SHEET_UNDER_PX ? "sheet" : "popper";
}
