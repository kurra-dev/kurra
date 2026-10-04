import { numberFormat } from "@/lib/i18n";

// Default English copy (CC-36).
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

const number = numberFormat();

export const tableMessages: TableMessages = {
  selectAllLabel: "Select all rows on this page",
  selectRowLabel: (label) => `Select ${label}`,
  expandRowLabel: (label) => `Show details for ${label}`,
  collapseRowLabel: (label) => `Hide details for ${label}`,
  moreFactsText: (count) => `+${number.format(count)}`,
  moreFactsLabel: (count) =>
    `Show ${number.format(count)} more ${count === 1 ? "detail" : "details"}`,
  sortMenuLabel: "Sort",
  selectToggleLabel: "Select",
  columnChooserLabel: "Columns",
  clearFiltersLabel: "Clear filters",
  activeFiltersText: (count) =>
    `${number.format(count)} ${count === 1 ? "filter" : "filters"} ${count === 1 ? "is" : "are"} active.`,
  detailsHeader: "Details",
  actionsHeader: "Actions",
  selectHeader: "Select",
  retryLabel: "Retry",
  sortAscendingLabel: "Ascending",
  sortDescendingLabel: "Descending",
  columnRequiredReason: "This column is always shown.",
};
