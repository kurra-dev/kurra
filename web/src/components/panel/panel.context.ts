import { createContext, use } from "react";

import type { PanelMessages } from "./panel.messages";

export type PanelContextValue = {
  titleId: string;
  bodyId: string;
  variant: "padded" | "flush" | "locked";
  collapsible: boolean;
  open: boolean;
  toggle: () => void;
  status: "ready" | "loading" | "error";
  showSkeleton: boolean;
  error: { message: React.ReactNode; onRetry?: () => void } | undefined;
  empty: React.ReactNode;
  locked: { feature: React.ReactNode; action: React.ReactNode } | undefined;
  messages: PanelMessages;
};

export const PanelContext = createContext<PanelContextValue | null>(null);

/** Every part outside `Panel` throws a named error (CC-10). */
export function usePanel(part: string): PanelContextValue {
  const value = use(PanelContext);
  if (!value) throw new Error(`${part} must be used inside Panel.`);
  return value;
}

/** True inside a Panel: nesting is an error (PNL-02). */
export const PanelNestingContext = createContext(false);
