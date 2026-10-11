import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

export type ComboboxMessages = {
  clearLabel: (fieldName: string) => string;
  searchingRow: string;
  noResults: (query: string) => string;
  errorRetryLabel: string;
  showingCount: (shown: number, total: number) => string;
  resultsAnnouncement: (count: number) => string;
  noResultsAnnouncement: string;
  selectedAnnouncement: (label: string) => string;
  revertedAnnouncement: string;
  recentLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useComboboxMessages(): ComboboxMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      clearLabel: (fieldName) =>
        t({
          id: "combobox.clear-label",
          message: `Clear ${{ fieldName }}`,
          comment:
            "Accessible name of the button that empties a search field. Clear is a verb. The field name is the field label, for example Package.",
        }),
      searchingRow: t({
        id: "combobox.searching-row",
        message: "Loading results",
        comment:
          "Shown in the list while more search results are being fetched.",
      }),
      noResults: (query) =>
        t({
          id: "combobox.no-results",
          message: `No results for “${{ query }}”`,
          comment:
            "Shown in the list when nothing matches what was typed. The query is the typed text.",
        }),
      errorRetryLabel: t({
        id: "combobox.error-retry-label",
        message: "Try again",
        comment:
          "Button next to the message shown when the search results couldn't be loaded.",
      }),
      showingCount: (shown, total) =>
        t({
          id: "combobox.showing-count",
          message: `Showing ${{ shown: format.number(shown) }} of ${{ total: format.number(total) }}. Keep typing to narrow the results.`,
          comment:
            "Shown at the end of the list when only part of the matches is listed. Shown is how many are listed, total is how many match.",
        }),
      resultsAnnouncement: (count) =>
        t({
          id: "combobox.results-announcement",
          message: plural(count, { one: "# result", other: "# results" }),
          comment:
            "Announced to screen readers after a search: how many results are listed.",
        }),
      noResultsAnnouncement: t({
        id: "combobox.no-results-announcement",
        message: "No results",
        comment: "Announced to screen readers when a search finds nothing.",
      }),
      selectedAnnouncement: (label) =>
        t({
          id: "combobox.selected-announcement",
          message: `${{ label }} selected`,
          comment:
            "Announced to screen readers after an option is chosen. The label is the option name.",
        }),
      revertedAnnouncement: t({
        id: "combobox.reverted-announcement",
        message:
          "That text doesn't match an option. Choose a value from the list.",
        comment:
          "Announced to screen readers when typed text that isn't an option is replaced by the previous value.",
      }),
      recentLabel: t({
        id: "combobox.recent-label",
        message: "Recent",
        comment:
          "Heading of the group of recently chosen options at the start of the list.",
      }),
    }),
    [t, format],
  );
}
