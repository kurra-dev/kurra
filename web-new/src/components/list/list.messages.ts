import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type ListMessages = {
  loadingLabel: string;
  emptyLabel: string;
  retryLabel: string;
  moreFactsText: (count: number) => string;
  moreFactsLabel: (count: number) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useListMessages(): ListMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      loadingLabel: t({
        id: "list.loading-label",
        message: "Loading items",
        comment: "Screen reader text while the items of a list load.",
      }),
      emptyLabel: t({
        id: "list.empty-label",
        message: "No items",
        comment: "Shown when a list has no items.",
      }),
      retryLabel: t({
        id: "list.retry-label",
        message: "Try again",
        comment: "Button that repeats a list load that failed.",
      }),
      moreFactsText: (count) =>
        t({
          id: "list.more-facts-text",
          message: plural(count, { one: "# more", other: "# more" }),
          comment:
            "Visible text of the button that reveals the details hidden on a narrow list item, for example 2 more. Keep it short.",
        }),
      moreFactsLabel: (count) =>
        t({
          id: "list.more-facts-label",
          message: plural(count, {
            one: "Show # more detail",
            other: "Show # more details",
          }),
          comment:
            "Accessible name of the button that reveals the details hidden on a narrow list item. Contains the visible text of the button.",
        }),
    }),
    [t],
  );
}
