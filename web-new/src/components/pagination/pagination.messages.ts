import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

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

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function usePaginationMessages(): PaginationMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      navLabel: t({
        id: "pagination.nav-label",
        message: "Pagination",
        comment:
          "Accessible name of the navigation that moves between pages of a list.",
      }),
      pageSizeCaption: t({
        id: "pagination.page-size-caption",
        message: "Rows",
        comment:
          "Visible caption before the page size menu. Must be contained in the full page size label.",
      }),
      previousLabel: t({
        id: "pagination.previous-label",
        message: "Previous",
        comment: "Button that shows the previous page of results.",
      }),
      nextLabel: t({
        id: "pagination.next-label",
        message: "Next",
        comment: "Button that shows the next page of results.",
      }),
      previousName: t({
        id: "pagination.previous-name",
        message: "Previous page",
        comment:
          "Accessible name of the previous page button. Contains the visible label.",
      }),
      nextName: t({
        id: "pagination.next-name",
        message: "Next page",
        comment:
          "Accessible name of the next page button. Contains the visible label.",
      }),
      pageSizeLabel: t({
        id: "pagination.page-size-label",
        message: "Rows per page",
        comment:
          "Accessible name of the menu that sets how many rows each page shows.",
      }),
      pageSizeOption: (size) =>
        t({
          id: "pagination.page-size-option",
          message: `${{ size: format.number(size) }} per page`,
          comment: "Option in the page size menu, for example 25 per page.",
        }),
      rangeWithTotal: (from, to, total) =>
        t({
          id: "pagination.range-with-total",
          message: `${{ from: format.number(from) }} to ${{ to: format.number(to) }} of ${{ total: format.number(total) }}`,
          comment:
            "Which rows are shown and how many there are in all, for example 1 to 25 of 1,204.",
        }),
      rangeWithoutTotal: (from, to) =>
        t({
          id: "pagination.range-without-total",
          message: `Showing ${{ from: format.number(from) }} to ${{ to: format.number(to) }}`,
          comment:
            "Which rows are shown when the total isn't known, for example Showing 1 to 25.",
        }),
      endOfResults: t({
        id: "pagination.end-of-results",
        message: "End of results",
        comment:
          "Shown when the last page has been reached and the total isn't known.",
      }),
      selectionCleared: t({
        id: "pagination.selection-cleared",
        message: "Selection cleared",
        comment:
          "Announced when moving to another page deselects the selected rows.",
      }),
      loadError: t({
        id: "pagination.load-error",
        message: "Couldn’t load the next page. Try again.",
        comment: "Error shown when a page of results fails to load.",
      }),
    }),
    [t, format],
  );
}
