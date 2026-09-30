// Default English copy (CC-36).
export type QueryInputMessages = {
  clearLabel: string;
  filtersLabel: string;
  removeLabel: (chip: string) => string;
  addedAnnouncement: (chip: string, count: number) => string;
  removedAnnouncement: (chip: string, count: number) => string;
  editingAnnouncement: (chip: string) => string;
  unknownFilter: (chip: string) => string;
  negationUnsupported: (chip: string, label: string) => string;
  invalidValue: (chip: string, label: string) => string;
};

/** "1 filter", "2 filters" (G-45). */
export const filterCount = (count: number) =>
  `${count} ${count === 1 ? "filter" : "filters"}`;

export const queryInputMessages: QueryInputMessages = {
  clearLabel: "Clear search",
  filtersLabel: "Filters",
  removeLabel: (chip) => `Remove ${chip}`,
  addedAnnouncement: (chip, count) => `Added ${chip}. ${filterCount(count)}.`,
  removedAnnouncement: (chip, count) =>
    `Removed ${chip}. ${filterCount(count)}.`,
  editingAnnouncement: (chip) => `Editing ${chip}.`,
  unknownFilter: (chip) =>
    `${chip} is not a filter, so it is searched as text.`,
  negationUnsupported: (chip, label) =>
    `${label} cannot be excluded, so ${chip} is searched as text.`,
  invalidValue: (chip, label) =>
    `${chip} is not a value ${label} accepts, so it is searched as text.`,
};
