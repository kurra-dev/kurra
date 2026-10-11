import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type LoadingIndicatorMessages = {
  doneLabel: string;
  updatedLabel: (relative: string) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useLoadingIndicatorMessages(): LoadingIndicatorMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      doneLabel: t({
        id: "loading-indicator.done-label",
        message: "Complete",
        comment:
          "Status shown and announced when a background job finishes and the caller gives no text of its own.",
      }),
      updatedLabel: (relative) =>
        t({
          id: "loading-indicator.updated-label",
          message: `Updated ${{ relative }}`,
          comment:
            "Says when data was last refreshed. The placeholder is a relative time that is already translated, for example 2 minutes ago, or now.",
        }),
    }),
    [t],
  );
}
