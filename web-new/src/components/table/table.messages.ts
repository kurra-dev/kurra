import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type TableMessages = {
  selectAllLabel: string;
  selectRowLabel: (label: string) => string;
  expandRowLabel: (label: string) => string;
  collapseRowLabel: (label: string) => string;
  moreFactsText: (count: number) => string;
  moreFactsLabel: (count: number) => string;
  sortMenuLabel: string;
  selectToggleLabel: string;
  columnChooserLabel: string;
  clearFiltersLabel: string;
  activeFiltersText: (count: number) => string;
  /** Names the sr-only header row's cells that have no visible header. */
  detailsHeader: string;
  actionsHeader: string;
  selectHeader: string;
  retryLabel: string;
  sortAscendingLabel: string;
  sortDescendingLabel: string;
  columnRequiredReason: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useTableMessages(): TableMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      selectAllLabel: t({
        id: "table.select-all-label",
        message: "Select all rows on this page",
        comment:
          "Accessible name of the checkbox in the table header that selects every row on the current page.",
      }),
      selectRowLabel: (label) =>
        t({
          id: "table.select-row-label",
          message: `Select ${{ label }}`,
          comment:
            "Accessible name of a row checkbox. The placeholder is the row’s name, for example a package and version.",
        }),
      expandRowLabel: (label) =>
        t({
          id: "table.expand-row-label",
          message: `Show details for ${{ label }}`,
          comment:
            "Accessible name of the button that expands a table row. The placeholder is the row’s name.",
        }),
      collapseRowLabel: (label) =>
        t({
          id: "table.collapse-row-label",
          message: `Hide details for ${{ label }}`,
          comment:
            "Accessible name of the button that collapses an expanded table row. The placeholder is the row’s name.",
        }),
      moreFactsText: (count) =>
        t({
          id: "table.more-facts-text",
          message: plural(count, { one: "# more", other: "# more" }),
          comment:
            "Visible text of the button that reveals the columns hidden on a narrow table, for example 2 more. Keep it short.",
        }),
      moreFactsLabel: (count) =>
        t({
          id: "table.more-facts-label",
          message: plural(count, {
            one: "Show # more detail",
            other: "Show # more details",
          }),
          comment:
            "Accessible name of the button that reveals the columns hidden on a narrow table. Contains the visible text of the button.",
        }),
      sortMenuLabel: t({
        id: "table.sort-menu-label",
        message: "Sort",
        comment:
          "Button that opens the menu for choosing the column and direction a table is sorted by. Verb.",
      }),
      selectToggleLabel: t({
        id: "table.select-toggle-label",
        message: "Select",
        comment:
          "Button that turns on row selection in a table on a narrow screen. Verb.",
      }),
      columnChooserLabel: t({
        id: "table.column-chooser-label",
        message: "Columns",
        comment:
          "Button and menu heading for choosing which table columns are shown.",
      }),
      clearFiltersLabel: t({
        id: "table.clear-filters-label",
        message: "Clear filters",
        comment:
          "Button in the no results state that removes every applied filter. Filter is a noun.",
      }),
      activeFiltersText: (count) =>
        t({
          id: "table.active-filters-text",
          message: plural(count, {
            one: "# filter is active.",
            other: "# filters are active.",
          }),
          comment:
            "Explains why a table has no rows: the number of applied filters. Filter is a noun.",
        }),
      detailsHeader: t({
        id: "table.details-header",
        message: "Details",
        comment:
          "Screen reader only name of the column that holds each row’s expand button.",
      }),
      actionsHeader: t({
        id: "table.actions-header",
        message: "Actions",
        comment:
          "Screen reader only name of the column that holds row actions.",
      }),
      selectHeader: t({
        id: "table.select-header",
        message: "Select",
        comment:
          "Screen reader only name of the column that holds the row selection controls. Verb.",
      }),
      retryLabel: t({
        id: "table.retry-label",
        message: "Try again",
        comment: "Button that repeats a table load that failed.",
      }),
      sortAscendingLabel: t({
        id: "table.sort-ascending-label",
        message: "Ascending",
        comment: "Menu option that sorts a table from lowest to highest.",
      }),
      sortDescendingLabel: t({
        id: "table.sort-descending-label",
        message: "Descending",
        comment: "Menu option that sorts a table from highest to lowest.",
      }),
      columnRequiredReason: t({
        id: "table.column-required-reason",
        message: "This column is always shown.",
        comment:
          "Reason shown next to a column in the column menu that can’t be hidden.",
      }),
    }),
    [t],
  );
}
