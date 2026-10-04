import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type CardMessages = {
  lockedText: string;
  lockedReason: (feature: string) => string;
  selectedText: string;
  loadingLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useCardMessages(): CardMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      lockedText: t({
        id: "card.locked-text",
        message: "Requires Enterprise",
        comment:
          "Line on a card for a feature that needs the Enterprise plan. Enterprise is a plan name.",
      }),
      lockedReason: (feature) =>
        t({
          id: "card.locked-reason",
          message: `${{ feature }} requires Enterprise.`,
          comment:
            "Explains why a card can't be used. The feature name comes first. Enterprise is a plan name.",
        }),
      selectedText: t({
        id: "card.selected",
        message: "Selected",
        comment:
          "Screen reader text on a choice card that is currently selected.",
      }),
      loadingLabel: t({
        id: "card.loading",
        message: "Loading",
        comment:
          "Screen reader text on a card whose content is still loading. Generic, because the card doesn't know what it will show.",
      }),
    }),
    [t],
  );
}
