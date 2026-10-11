import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type SectionHeaderMessages = {
  expandLabel: string;
  collapseLabel: string;
  moreActionsLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSectionHeaderMessages(): SectionHeaderMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      expandLabel: t({
        id: "section-header.expand",
        message: "Expand section",
        comment:
          "Accessible name of a section's toggle when the section has no title text. The section is collapsed.",
      }),
      collapseLabel: t({
        id: "section-header.collapse",
        message: "Collapse section",
        comment:
          "Accessible name of a section's toggle when the section has no title text. The section is expanded.",
      }),
      moreActionsLabel: t({
        id: "section-header.more-actions",
        message: "More actions",
        comment:
          "Accessible name of the menu button that holds a section's extra actions.",
      }),
    }),
    [t],
  );
}
