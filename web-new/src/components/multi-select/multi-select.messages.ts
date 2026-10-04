import { formatNumber } from "@/lib/i18n";

// Default English copy (CC-36).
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

const count = (n: number) => formatNumber(n);
const options = (n: number) => (n === 1 ? "1 option" : `${count(n)} options`);

export const multiSelectMessages: MultiSelectMessages = {
  selectedCount: (n) => `${count(n)} selected`,
  clearAll: "Clear all",
  selectAll: "Select all",
  removeLabel: (label) => `Remove ${label}`,
  overflowLabel: (n) => `Show ${count(n)} more selected`,
  overflowText: (n) => `+${count(n)}`,
  searchLabel: "Search",
  noResults: (query) => `No results for “${query}”`,
  limitMessage: (min, max) => {
    if (min !== undefined && max !== undefined) {
      return `Choose ${count(min)} to ${count(max)} options`;
    }
    if (min !== undefined) return `Choose at least ${options(min)}`;
    if (max !== undefined) return `Choose at most ${options(max)}`;
    return "";
  },
  errorRetryLabel: "Retry",
};
