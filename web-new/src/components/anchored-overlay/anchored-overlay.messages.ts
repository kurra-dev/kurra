import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type AnchoredOverlayMessages = {
  back: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useAnchoredOverlayMessages(): AnchoredOverlayMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      back: t({
        id: "anchored-overlay.back",
        message: "Back",
        comment:
          "Button at the top of a nested menu level on a small screen. It returns to the previous menu level.",
      }),
    }),
    [t],
  );
}
