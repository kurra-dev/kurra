import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

export type MultiSelectMessages = {
  selectedCount: (count: number) => string;
  clearAll: string;
  selectAll: string;
  removeLabel: (label: string) => string;
  overflowLabel: (count: number) => string;
  overflowText: (count: number) => string;
  searchLabel: string;
  noResults: (query: string) => string;
  limitMessage: (min: number | undefined, max: number | undefined) => string;
  errorRetryLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useMultiSelectMessages(): MultiSelectMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      selectedCount: (count) =>
        t({
          id: "multi-select.selected-count",
          message: `${{ count: format.number(count) }} selected`,
          comment:
            "Summary of a multiple choice list and screen reader announcement: how many options are chosen, for example 3 selected.",
        }),
      clearAll: t({
        id: "multi-select.clear-all",
        message: "Clear all",
        comment:
          "Button in the options list that unchecks every chosen option. Clear is a verb.",
      }),
      selectAll: t({
        id: "multi-select.select-all",
        message: "Select all",
        comment:
          "Button in the options list that checks every option in the group.",
      }),
      removeLabel: (label) =>
        t({
          id: "multi-select.remove-label",
          message: `Remove ${{ label }}`,
          comment:
            "Accessible name of the button that unchooses one option. The label is the option name.",
        }),
      overflowLabel: (count) =>
        t({
          id: "multi-select.overflow-label",
          message: plural(count, {
            one: "Show # more selected option",
            other: "Show # more selected options",
          }),
          comment:
            "Accessible name of the button that shows chosen options that don't fit. The number is how many are hidden.",
        }),
      overflowText: (count) =>
        t({
          id: "multi-select.overflow-text",
          message: `+${{ count: format.number(count) }}`,
          comment:
            "Compact chip that shows how many more chosen options are hidden, for example +3. Its accessible name spells the meaning out.",
        }),
      searchLabel: t({
        id: "multi-select.search-label",
        message: "Search options",
        comment:
          "Accessible name and placeholder of the box that filters the list of options.",
      }),
      noResults: (query) =>
        t({
          id: "multi-select.no-results",
          message: `No results for “${{ query }}”`,
          comment:
            "Shown in the list when nothing matches what was typed. The query is the typed text.",
        }),
      limitMessage: (min, max) => {
        if (min !== undefined && max !== undefined) {
          return t({
            id: "multi-select.limit-range",
            message: `Choose from ${{ min: format.number(min) }} to ${plural(max, { one: "# option", other: "# options" })}.`,
            comment:
              "Validation message when the number of chosen options is outside the allowed range. Both numbers are included. The plural follows the larger number.",
          });
        }
        if (min !== undefined) {
          return t({
            id: "multi-select.limit-minimum",
            message: `Choose at least ${plural(min, { one: "# option", other: "# options" })}.`,
            comment:
              "Validation message when too few options are chosen. The number is the smallest allowed count.",
          });
        }
        if (max !== undefined) {
          return t({
            id: "multi-select.limit-maximum",
            message: `Choose at most ${plural(max, { one: "# option", other: "# options" })}.`,
            comment:
              "Validation message when too many options are chosen. The number is the largest allowed count.",
          });
        }
        return "";
      },
      errorRetryLabel: t({
        id: "multi-select.error-retry-label",
        message: "Try again",
        comment:
          "Button next to the message shown when the options couldn't be loaded.",
      }),
    }),
    [t, format],
  );
}
