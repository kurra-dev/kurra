import type { ComponentType, ReactNode } from "react";

// Providers every component may assume at the app root (CC-63 item 3). The modules
// below do not exist until their components land; the globs then resolve to nothing and
// the provider is skipped. Used by the gallery harness and by `renderWithProviders`.
// Literal glob patterns only: Vite analyses them statically.

type ProviderModule = Record<string, unknown>;
const mods = {
  tooltip: import.meta.glob("/src/components/tooltip/index.ts", {
    eager: true,
  }),
  liveRegion: import.meta.glob("/src/components/live-region/index.ts", {
    eager: true,
  }),
  overlayStack: import.meta.glob("/src/components/overlay-stack/index.ts", {
    eager: true,
  }),
  toast: import.meta.glob("/src/components/toast/index.ts", { eager: true }),
} satisfies Record<string, Record<string, unknown>>;

function pick<P>(
  glob: Record<string, unknown>,
  exportName: string,
): ComponentType<P> | null {
  const mod = Object.values(glob)[0] as ProviderModule | undefined;
  const found = mod?.[exportName];
  return typeof found === "function" ? (found as ComponentType<P>) : null;
}

type Children = { children?: ReactNode };
const TooltipProvider = pick<Children>(mods.tooltip, "TooltipProvider");
const LiveRegionProvider = pick<Children>(
  mods.liveRegion,
  "LiveRegionProvider",
);
const OverlayStack = pick<Children & { pathname: string }>(
  mods.overlayStack,
  "OverlayStack",
);

const ToastProvider = pick<Children>(mods.toast, "ToastProvider");

/** Wraps children in whichever shared providers exist yet: TooltipProvider > LiveRegionProvider > OverlayStack > ToastProvider. */
export function AppProviders({
  children,
  toast = true,
}: {
  children?: ReactNode;
  /** false: no app-level ToastProvider (a test or state that mounts its own with a private store). */
  toast?: boolean;
}) {
  let tree = children;
  if (ToastProvider && toast) tree = <ToastProvider>{tree}</ToastProvider>;
  if (OverlayStack) tree = <OverlayStack pathname="/">{tree}</OverlayStack>;
  if (LiveRegionProvider)
    tree = <LiveRegionProvider>{tree}</LiveRegionProvider>;
  if (TooltipProvider) tree = <TooltipProvider>{tree}</TooltipProvider>;
  return <>{tree}</>;
}
