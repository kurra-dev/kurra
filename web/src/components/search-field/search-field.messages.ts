import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type SearchFieldMessages = {
  clearLabel: string;
  triggerLabel: string;
  resultCount: (count: number) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSearchFieldMessages(): SearchFieldMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      clearLabel: t({
        id: "search-field.clear-label",
        message: "Clear search",
        comment: "Accessible name of the button that empties the search field.",
      }),
      triggerLabel: t({
        id: "search-field.trigger-label",
        message: "Search",
        comment:
          "Label of the top bar button that opens the Search page. A verb.",
      }),
      resultCount: (count) =>
        t({
          id: "search-field.result-count",
          message: plural(count, { one: "# result", other: "# results" }),
          comment:
            "Announced to screen readers after a search, for example 12 results.",
        }),
    }),
    [t],
  );
}
