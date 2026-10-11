import { useRoot } from "./anchored-overlay-context";
import type { AnchoredOverlayContext } from "./anchored-overlay.types";

export function useAnchoredOverlay(): AnchoredOverlayContext {
  return useRoot("useAnchoredOverlay").api;
}
