import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type PageHeaderMessages = {
  moreActionsLabel: string;
  showMoreLabel: string;
  showLessLabel: string;
  overflowChipLabel: (count: number) => string;
  condensedLandmarkLabel: string;
  retryLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function usePageHeaderMessages(): PageHeaderMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      moreActionsLabel: t({
        id: "page-header.more-actions",
        message: "More actions",
        comment:
          "Accessible name of the menu button that holds the page header's extra actions.",
      }),
      showMoreLabel: t({
        id: "page-header.show-more",
        message: "Show more",
        comment:
          "Button that expands a clipped page description to its full text.",
      }),
      showLessLabel: t({
        id: "page-header.show-less",
        message: "Show less",
        comment: "Button that collapses an expanded page description.",
      }),
      overflowChipLabel: (count) =>
        t({
          id: "page-header.overflow-chip",
          message: `${{ count: format.number(count) }} more`,
          comment:
            "Screen reader text for the chip that stands for badges that don't fit, for example 2 more.",
        }),
      condensedLandmarkLabel: t({
        id: "page-header.condensed-landmark",
        message: "Page title and primary action",
        comment:
          "Accessible name of the compact bar that replaces the page header after the reader scrolls down.",
      }),
      retryLabel: t({
        id: "page-header.retry",
        message: "Try again",
        comment: "Button that repeats a page load that failed.",
      }),
    }),
    [t, format],
  );
}
