// Default English copy (CC-36).
export type DropdownMenuMessages = {
  rowActionsLabel: (rowName: string) => string;
  drillBackLabel: string;
  noResults: string;
  /** Announced through the live region as the search narrows the list. */
  resultCount: (count: number) => string;
  /** Sheet title when neither the content nor the trigger has a name. */
  menuLabel: string;
};

export const dropdownMenuMessages: DropdownMenuMessages = {
  rowActionsLabel: (rowName) => `Actions for ${rowName}`,
  drillBackLabel: "Back",
  noResults: "No results",
  resultCount: (count) => (count === 1 ? "1 result" : `${count} results`),
  menuLabel: "Menu",
};
