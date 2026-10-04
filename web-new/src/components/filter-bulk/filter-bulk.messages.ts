import { numberFormat, pluralRules } from "@/lib/i18n";

// Default English copy (CC-36). Counts use Intl.NumberFormat and Intl.PluralRules (G-42, G-45).
export type FilterBulkNoun = { one: string; other: string };

export type FilterBulkMessages = {
  selectedOnPage: (count: number) => string;
  selectedAcrossPages: (count: number) => string;
  allMatchingSelected: (total: number, noun: string) => string;
  selectAllMatching: (total: number) => string;
  clearSelection: string;
  actionsLabel: string;
  bulkRegionLabel: string;
  moreFiltersLabel: string;
  clearFiltersLabel: string;
  resultCount: (total: number, noun: FilterBulkNoun) => string;
  noResults: string;
  appliedToast: (done: string, count: number, noun: FilterBulkNoun) => string;
  skippedToast: (skipped: number, already: string) => string;
  undoLabel: string;
  failedAlert: (failed: number, noun: FilterBulkNoun) => string;
  retryLabel: string;
  confirmTitle: (verb: string, count: number, noun: FilterBulkNoun) => string;
  confirmLabel: (verb: string, count: number, noun: FilterBulkNoun) => string;
  cancelLabel: string;
  /** Accessible name of the filter row (added: the real toolbar needs a name). */
  filtersLabel: string;
};

const format = numberFormat();
const plural = pluralRules();

export const formatCount = (count: number) => format.format(count);
export const nounFor = (count: number, noun: FilterBulkNoun) =>
  plural.select(count) === "one" ? noun.one : noun.other;

const counted = (count: number, noun: FilterBulkNoun) =>
  `${formatCount(count)} ${nounFor(count, noun)}`;

export const filterBulkMessages: FilterBulkMessages = {
  selectedOnPage: (count) => `${formatCount(count)} selected on this page`,
  selectedAcrossPages: (count) => `${formatCount(count)} selected`,
  allMatchingSelected: (total, noun) =>
    `All ${formatCount(total)} matching ${noun} selected`,
  selectAllMatching: (total) => `Select all ${formatCount(total)} matching`,
  clearSelection: "Clear selection",
  actionsLabel: "Actions",
  bulkRegionLabel: "Bulk actions",
  moreFiltersLabel: "More filters",
  clearFiltersLabel: "Clear filters",
  resultCount: counted,
  noResults: "No versions match these filters",
  appliedToast: (done, count, noun) => `${done} ${counted(count, noun)}`,
  skippedToast: (skipped, already) =>
    `${skipped === 1 ? "1 was" : `${formatCount(skipped)} were`} already ${already}`,
  undoLabel: "Undo",
  failedAlert: (failed, noun) => `Couldn't update ${counted(failed, noun)}`,
  retryLabel: "Retry",
  confirmTitle: (verb, count, noun) => `${verb} ${counted(count, noun)}?`,
  confirmLabel: (verb, count, noun) => `${verb} ${counted(count, noun)}`,
  cancelLabel: "Cancel",
  filtersLabel: "Filter and sort",
};
