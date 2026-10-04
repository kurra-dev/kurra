import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type ToolbarMessages = {
  filtersLabel: string;
  filtersDrawerTitle: string;
  applyFiltersLabel: string;
  clearAllLabel: string;
  moreLabel: string;
  appliedLabel: string;
  removeFilterLabel: (filter: string) => string;
  moreAppliedText: (count: number) => string;
  moreAppliedLabel: (count: number) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useToolbarMessages(): ToolbarMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      filtersLabel: t({
        id: "toolbar.filters-label",
        message: "Filters",
        comment:
          "Button that opens the panel with the filters that don't fit in the toolbar. Filter is a noun.",
      }),
      filtersDrawerTitle: t({
        id: "toolbar.filters-drawer-title",
        message: "Filters",
        comment: "Title of the panel that holds the filters. Filter is a noun.",
      }),
      applyFiltersLabel: t({
        id: "toolbar.apply-filters-label",
        message: "Apply filters",
        comment:
          "Button in the filters panel that applies the chosen filters and closes the panel. Filter is a noun.",
      }),
      clearAllLabel: t({
        id: "toolbar.clear-all-label",
        message: "Clear filters",
        comment:
          "Button that removes every applied filter, in the toolbar and in the filters panel. Filter is a noun.",
      }),
      moreLabel: t({
        id: "toolbar.more-label",
        message: "More options",
        comment:
          "Accessible name of the icon button that opens a menu with the sort and the actions that don't fit in the toolbar.",
      }),
      appliedLabel: t({
        id: "toolbar.applied-label",
        message: "Applied filters",
        comment:
          "Accessible name of the list of filters that are currently applied. Filter is a noun.",
      }),
      removeFilterLabel: (filter) =>
        t({
          id: "toolbar.remove-filter-label",
          message: `Remove filter ${{ filter }}`,
          comment:
            "Accessible name of the button that removes one applied filter. The placeholder is the filter's own label, for example Ecosystem: npm. Filter is a noun.",
        }),
      moreAppliedText: (count) =>
        t({
          id: "toolbar.more-applied-text",
          message: plural(count, { one: "# more", other: "# more" }),
          comment:
            "Visible text of the button that shows the applied filters that were folded away, for example 3 more. Keep it short.",
        }),
      moreAppliedLabel: (count) =>
        t({
          id: "toolbar.more-applied-label",
          message: plural(count, {
            one: "Show # more filter",
            other: "Show # more filters",
          }),
          comment:
            "Accessible name of the button that shows the applied filters that were folded away. Contains the visible text of the button. Filter is a noun.",
        }),
    }),
    [t],
  );
}
