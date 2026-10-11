import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

// Ecosystem names are product spelling and are not translated: see ECOSYSTEM_NAMES in the registry.
export type EcosystemTileMessages = { loadingLabel: string };

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useEcosystemTileMessages(): EcosystemTileMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      loadingLabel: t({
        id: "ecosystem-tile.loading",
        message: "Loading",
        comment:
          "Screen reader text on an ecosystem tile whose name is still loading.",
      }),
    }),
    [t],
  );
}
