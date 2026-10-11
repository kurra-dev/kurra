import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type AnchorNavMessages = { label: string };

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useAnchorNavMessages(): AnchorNavMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      label: t({
        id: "anchor-nav.label",
        message: "On this page",
        comment:
          "Visible label and accessible name of the list of links that jump to the sections of the current page.",
      }),
    }),
    [t],
  );
}
