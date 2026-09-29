import { createContext, useContext } from "react";

import type { DrawerSize, DrawerVariant } from "./drawer.types";

export type RootCtx = {
  open: boolean;
  variant: DrawerVariant;
  effectiveModal: boolean;
};
export const DrawerRootContext = createContext<RootCtx | null>(null);

export type ContentCtx = {
  /** True inside a mounted `DrawerContent`; a bare `DrawerSurface` (static drawing) is not live. */
  live: boolean;
  inspector: boolean;
  size: DrawerSize;
  registerDescription: (node: HTMLElement | null) => void;
  closeLabel: string;
  openAsPageLabel: string;
};

export const DrawerContentContext = createContext<ContentCtx>({
  live: false,
  inspector: false,
  size: "md",
  registerDescription: () => undefined,
  closeLabel: "Close",
  openAsPageLabel: "Open as page",
});

export type DrawerContext = {
  readonly open: boolean;
  readonly variant: DrawerVariant;
  readonly effectiveModal: boolean;
};

/** Open state, requested variant and whether the panel is currently modal. Throws outside a `Drawer` (CC-10). */
export function useDrawer(): DrawerContext {
  const root = useContext(DrawerRootContext);
  if (!root) throw new Error("useDrawer must be used within Drawer");
  return {
    open: root.open,
    variant: root.variant,
    effectiveModal: root.effectiveModal,
  };
}
