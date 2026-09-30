import type { ReactNode } from "react";
import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";

import { LiveRegionProvider } from "@/components/live-region";
import { OverlayStack } from "@/components/overlay-stack";
import { TooltipProvider } from "@/components/tooltip";
import { ToastProvider } from "@/components/toast";
import {
  ShortcutRegistryProvider,
  defaultPageLabels,
  defaultShortcuts,
} from "@/components/keyboard-shortcut-sheet";

/** Outside the router: the query client only. */
export function QueryProviders({
  client,
  children,
}: {
  client: QueryClient;
  children: ReactNode;
}) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

// Only the app root element goes inert under a modal: the overlay root (toasts, layers) lives outside it.
const appRootTargets = () => {
  const el = document.getElementById("root");
  return el ? [el] : [];
};

/**
 * The design-system app-root providers (web-new/README.md, CC-63), mounted once inside the router so
 * OverlayStack can follow the committed pathname. ShortcutRegistryProvider mounts KbdProvider itself.
 */
export function DesignSystemProviders({
  pathname,
  children,
}: {
  pathname: string;
  children: ReactNode;
}) {
  return (
    <TooltipProvider>
      <LiveRegionProvider>
        <OverlayStack pathname={pathname} inertTargets={appRootTargets}>
          <ToastProvider>
            <ShortcutRegistryProvider
              shortcuts={defaultShortcuts}
              pageLabels={defaultPageLabels}
              page={null}
            >
              {children}
            </ShortcutRegistryProvider>
          </ToastProvider>
        </OverlayStack>
      </LiveRegionProvider>
    </TooltipProvider>
  );
}
