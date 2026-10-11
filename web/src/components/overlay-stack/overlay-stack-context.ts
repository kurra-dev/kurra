import { createContext, useContext } from "react";

import type { OverlayRegistry } from "./overlay-registry";
import type { ScopeAttributes } from "./overlay-stack.types";

export type OverlayRuntime = {
  store: OverlayRegistry;
  container: HTMLElement | null;
  scope: ScopeAttributes;
  setBottomInset: (px: number) => void;
};

export const OverlayRuntimeContext = createContext<OverlayRuntime | null>(null);

/** Id of the registered overlay whose surface encloses the caller (React tree, never the DOM). */
export const OverlayEntryContext = createContext<string | null>(null);

export function useOverlayRuntime(): OverlayRuntime {
  const ctx = useContext(OverlayRuntimeContext);
  if (!ctx) throw new Error("useOverlayStack must be used within OverlayStack");
  return ctx;
}
