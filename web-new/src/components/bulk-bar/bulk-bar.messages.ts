import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type BulkBarMessages = {
  groupLabel: string;
  selectedCount: (count: number) => string;
  allSelectedCount: (total: number) => string;
  clearSelectionLabel: string;
  moreLabel: string;
  actionWithCount: (label: string, count: number) => string;
  pageOfTotal: (count: number, total: number) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useBulkBarMessages(): BulkBarMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      groupLabel: t({
        id: "bulk-bar.group-label",
        message: "Bulk actions",
        comment:
          "Accessible name of the toolbar of actions that apply to every selected row.",
      }),
      selectedCount: (count) =>
        t({
          id: "bulk-bar.selected-count",
          message: `${{ count: format.number(count) }} selected`,
          comment:
            "Number of selected rows, shown in the bulk action bar, for example 12 selected.",
        }),
      allSelectedCount: (total) =>
        t({
          id: "bulk-bar.all-selected-count",
          message: `All ${{ total: format.number(total) }} selected`,
          comment:
            "Shown when every row that matches the filters is selected, including rows on other pages, for example All 1,204 selected.",
        }),
      clearSelectionLabel: t({
        id: "bulk-bar.clear-selection-label",
        message: "Clear selection",
        comment: "Button that deselects every selected row.",
      }),
      moreLabel: t({
        id: "bulk-bar.more-label",
        message: "More actions",
        comment:
          "Accessible name of the icon button that opens the remaining bulk actions.",
      }),
      actionWithCount: (label, count) =>
        t({
          id: "bulk-bar.action-with-count",
          message: `${{ label }} (${{ count: format.number(count) }})`,
          comment:
            "Bulk action button that shows how many rows it affects. The first placeholder is the action’s own label, a verb, for example Allow, so the result reads Allow (12).",
        }),
      pageOfTotal: (count, total) =>
        t({
          id: "bulk-bar.page-of-total",
          message: `${{ count: format.number(count) }} selected on this page, ${{ total: format.number(total) }} in total.`,
          comment:
            "Explains that only the rows on the current page are selected, and how many rows match the filters in all. A link to select all of them follows this sentence.",
        }),
    }),
    [t, format],
  );
}
