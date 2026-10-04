import { numberFormat } from "@/lib/i18n";

// Default English copy (CC-36).
export type PageSize = 25 | 50 | 100;

export type PaginationMessages = {
  navLabel: string;
  /** Visible caption before the size select; a substring of `pageSizeLabel`. */
  pageSizeCaption: string;
  previousLabel: string;
  nextLabel: string;
  previousName: string;
  nextName: string;
  pageSizeLabel: string;
  pageSizeOption: (size: PageSize) => string;
  rangeWithTotal: (from: number, to: number, total: number) => string;
  rangeWithoutTotal: (from: number, to: number) => string;
  endOfResults: string;
  selectionCleared: string;
  loadError: string;
};

const number = numberFormat();

export const paginationMessages: PaginationMessages = {
  navLabel: "Pagination",
  pageSizeCaption: "Rows",
  previousLabel: "Previous",
  nextLabel: "Next",
  previousName: "Previous page",
  nextName: "Next page",
  pageSizeLabel: "Rows per page",
  pageSizeOption: (size) => `${size} per page`,
  rangeWithTotal: (from, to, total) =>
    `${number.format(from)} to ${number.format(to)} of ${number.format(total)}`,
  rangeWithoutTotal: (from, to) =>
    `Showing ${number.format(from)} to ${number.format(to)}`,
  endOfResults: "End of results",
  selectionCleared: "Selection cleared",
  loadError: "Couldn't load the next page. Try again.",
};
