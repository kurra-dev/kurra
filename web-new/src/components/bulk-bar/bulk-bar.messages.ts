import { numberFormat } from "@/lib/i18n";

// Default English copy (CC-36).
export type BulkBarMessages = {
  groupLabel: string;
  selectedCount: (count: number) => string;
  allSelectedCount: (total: number) => string;
  clearSelectionLabel: string;
  moreLabel: string;
  actionWithCount: (label: string, count: number) => string;
  pageOfTotal: (count: number, total: number) => string;
};

const format = numberFormat();

export const bulkBarMessages: BulkBarMessages = {
  groupLabel: "Bulk actions",
  selectedCount: (count) => `${format.format(count)} selected`,
  allSelectedCount: (total) => `All ${format.format(total)} selected`,
  clearSelectionLabel: "Clear selection",
  moreLabel: "More",
  actionWithCount: (label, count) => `${label} ${format.format(count)}`,
  pageOfTotal: (count, total) =>
    `${format.format(count)} of ${format.format(total)} on this page.`,
};
