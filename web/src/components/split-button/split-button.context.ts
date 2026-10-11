import { createContext, useContext, type RefObject } from "react";

import type { Unavailable } from "@/lib/types";

import type { SplitButtonVariant } from "./split-button.variants";

export type SplitButtonContext = {
  variant: SplitButtonVariant;
  unavailable: Unavailable | undefined;
  disabled: boolean;
  /** Measured width of the root and the inline offset of the chevron inside it (R-37). */
  measuredWidth: number;
  triggerOffset: number;
  /** Id of the shared reason text both segments are described by (CC-27). */
  reasonId: string | undefined;
  mainBusy: boolean;
  setMainPending: (pending: boolean) => void;
  setMainLoading: (loading: boolean) => void;
  /** Main segment Arrow Down opens the menu (SPB-04). */
  openMenuRef: RefObject<(() => void) | null>;
};

export const SplitButtonCtx = createContext<SplitButtonContext | null>(null);

export function useSplitButton(part: string): SplitButtonContext {
  const ctx = useContext(SplitButtonCtx);
  if (!ctx) throw new Error(`${part} must be used inside SplitButton.`);
  return ctx;
}
