import { createContext, useContext } from "react";

import type { OverlayLayerState } from "@/components/overlay-stack";

export type TooltipKind = "name" | "explanation" | "truncated";
export type DescribedBy = "open" | "always" | "never";

export type TooltipContextValue = {
  kind: TooltipKind;
  describedBy: DescribedBy;
  descriptionId: string;
  layer: OverlayLayerState;
  trigger: HTMLElement | null;
  setTrigger: (el: HTMLElement | null) => void;
  setText: (text: string) => void;
  /** The id of the mounted tooltip element, which Radix appends to the trigger's aria-describedby while open. */
  contentId: string;
  setContentId: (id: string) => void;
  /** Gated open request: rejects an open on a trigger that is not truncated. */
  request: (open: boolean) => void;
  longPress: boolean;
};

export const TooltipContext = createContext<TooltipContextValue | null>(null);

export function useTooltipContext(part: string): TooltipContextValue {
  const ctx = useContext(TooltipContext);
  if (!ctx) throw new Error(`${part} must be used inside Tooltip.`);
  return ctx;
}
