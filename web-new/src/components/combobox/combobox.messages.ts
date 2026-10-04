import { formatNumber } from "@/lib/i18n";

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

const count = (n: number) => formatNumber(n);

export const comboboxMessages: ComboboxMessages = {
  clearLabel: (fieldName) => `Clear ${fieldName}`,
  searchingRow: "Searching",
  noResults: (query) => `No results for “${query}”`,
  errorRetryLabel: "Retry",
  showingCount: (shown, total) =>
    `Showing ${count(shown)} of ${count(total)}. Keep typing to narrow.`,
  resultsAnnouncement: (n) => (n === 1 ? "1 result" : `${count(n)} results`),
  noResultsAnnouncement: "No results",
  selectedAnnouncement: (label) => `${label} selected`,
  revertedAnnouncement: "Choose a value from the list",
  recentLabel: "Recent",
};
