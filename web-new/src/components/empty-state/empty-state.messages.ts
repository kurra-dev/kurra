import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type EmptyStateMessages = {
  noResultsAnnouncement: string;
  lockedChip: (planName: string) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useEmptyStateMessages(): EmptyStateMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      noResultsAnnouncement: t({
        id: "empty-state.no-results-announcement",
        message: "0 results",
        comment:
          "Announced to screen readers when a search or filter returns nothing.",
      }),
      lockedChip: (planName) =>
        t({
          id: "empty-state.locked-chip",
          message: `Requires ${{ planName }}`,
          comment:
            "Says which plan unlocks a feature, for example Requires Enterprise. The placeholder is a plan name and stays untranslated.",
        }),
    }),
    [t],
  );
}
