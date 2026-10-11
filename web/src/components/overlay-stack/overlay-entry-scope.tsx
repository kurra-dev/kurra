import type { ReactNode } from "react";

import { OverlayEntryContext } from "./overlay-stack-context";

/** Wrap what renders inside a registered surface so overlays opened from it find their parent (OVS-03). */
export function OverlayEntryScope({
  id,
  children,
}: {
  id: string;
  children?: ReactNode;
}) {
  return (
    <OverlayEntryContext.Provider value={id}>
      {children}
    </OverlayEntryContext.Provider>
  );
}
