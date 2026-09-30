import {
  createContext,
  useContext,
  type MutableRefObject,
  type RefObject,
} from "react";

import type { OverlayLayerState } from "../overlay-stack";
import type {
  AnchoredAlign,
  AnchoredCloseReason,
  AnchoredOverlayContext,
  AnchoredOverlayVariant,
  AnchoredOwner,
  AnchoredPopup,
  AnchoredSidePreference,
} from "./anchored-overlay.types";

export type EscapeGuard = ((event: KeyboardEvent) => void) | undefined;

export type RootContext = {
  owner: AnchoredOwner;
  variant: AnchoredOverlayVariant;
  align: AnchoredAlign;
  popup: AnchoredPopup;
  matchTriggerWidth: boolean;
  itemCount: number | undefined;
  presentation: "popper" | "sheet";
  open: boolean;
  /** Sets the reason, then closes. */
  commit: (reason: AnchoredCloseReason) => void;
  handleOpenChange: (next: boolean) => void;
  closeReasonRef: RefObject<AnchoredCloseReason | null>;
  measureRef: MutableRefObject<Element | null>;
  setTrigger: (element: Element | null) => void;
  setAnchor: (element: Element | null) => void;
  guardRef: MutableRefObject<EscapeGuard>;
  /** The sheet's level stack registers here; returns true when it popped one level (Escape). */
  popLevelRef: MutableRefObject<(() => boolean) | undefined>;
  reportSide: (side: AnchoredSidePreference | null) => void;
  api: AnchoredOverlayContext;
};

export const RootCtx = createContext<RootContext | null>(null);

export function useRoot(part: string): RootContext {
  const ctx = useContext(RootCtx);
  if (!ctx) throw new Error(`${part} must be used within AnchoredOverlay`);
  return ctx;
}

export const PopperCtx = createContext<{ overlay: OverlayLayerState } | null>(
  null,
);
