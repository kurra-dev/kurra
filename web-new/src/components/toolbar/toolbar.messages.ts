export type ToolbarMessages = {
  filtersLabel: string;
  filtersDrawerTitle: string;
  applyFiltersLabel: string;
  clearAllLabel: string;
  moreLabel: string;
  appliedLabel: string;
  removeFilterLabel: (filter: string) => string;
  moreAppliedLabel: (count: number) => string;
};

export const toolbarMessages: ToolbarMessages = {
  filtersLabel: "Filters",
  filtersDrawerTitle: "Filters",
  applyFiltersLabel: "Apply filters",
  clearAllLabel: "Clear all",
  moreLabel: "More",
  appliedLabel: "Applied filters",
  removeFilterLabel: (filter) => `Remove filter ${filter}`,
  moreAppliedLabel: (count) =>
    `${count} more ${count === 1 ? "filter" : "filters"}`,
};
