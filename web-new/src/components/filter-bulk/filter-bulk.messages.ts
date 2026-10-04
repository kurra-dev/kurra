import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { numberFormat, pluralRules } from "@/lib/i18n";

export type FilterBulkNoun = { one: string; other: string };

export type FilterBulkMessages = {
  selectedOnPage: (count: number) => string;
  selectedAcrossPages: (count: number) => string;
  allMatchingSelected: (total: number, noun: string) => string;
  selectAllMatching: (total: number, noun: string) => string;
  clearSelection: string;
  actionsLabel: string;
  bulkRegionLabel: string;
  moreFiltersLabel: string;
  clearFiltersLabel: string;
  resultCount: (total: number, noun: FilterBulkNoun) => string;
  noResults: (noun: string) => string;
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
const rules = pluralRules();

export const formatCount = (count: number) => format.format(count);
/** The caller's noun for a count, chosen by the active locale's plural rules. */
export const nounFor = (count: number, noun: FilterBulkNoun) =>
  rules.select(count) === "one" ? noun.one : noun.other;

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useFilterBulkMessages(): FilterBulkMessages {
  const { t, i18n } = useLingui();
  return useMemo(
    () => ({
      selectedOnPage: (count) =>
        t({
          id: "filter-bulk.selected-on-page",
          message: plural(count, {
            one: "# selected on this page",
            other: "# selected on this page",
          }),
          comment:
            "Number of selected rows when every selected row is on the current page, for example 12 selected on this page.",
        }),
      selectedAcrossPages: (count) =>
        t({
          id: "filter-bulk.selected-across-pages",
          message: plural(count, { one: "# selected", other: "# selected" }),
          comment:
            "Number of selected rows when the selection includes rows on other pages, for example 40 selected.",
        }),
      allMatchingSelected: (total, noun) =>
        t({
          id: "filter-bulk.all-matching-selected",
          message: `All ${{ total: formatCount(total) }} matching ${{ noun }} selected`,
          comment:
            "Shown when every item that matches the filters is selected. The noun placeholder is the plural name of the items, for example versions, so the result reads All 1,204 matching versions selected.",
        }),
      selectAllMatching: (total, noun) =>
        t({
          id: "filter-bulk.select-all-matching",
          message: `Select all ${{ total: formatCount(total) }} matching ${{ noun }}`,
          comment:
            "Link that extends the selection to every item that matches the filters, including other pages. The noun placeholder is the plural name of the items, for example versions.",
        }),
      clearSelection: t({
        id: "filter-bulk.clear-selection",
        message: "Clear selection",
        comment: "Button that deselects every selected row.",
      }),
      actionsLabel: t({
        id: "filter-bulk.actions-label",
        message: "More actions",
        comment:
          "Accessible name of the icon button that opens the remaining actions for the selected rows.",
      }),
      bulkRegionLabel: t({
        id: "filter-bulk.bulk-region-label",
        message: "Bulk actions",
        comment:
          "Accessible name of the region of actions that apply to every selected row.",
      }),
      moreFiltersLabel: t({
        id: "filter-bulk.more-filters-label",
        message: "More filters",
        comment:
          "Title of the panel that holds the filters that don’t fit in the toolbar. Filter is a noun.",
      }),
      clearFiltersLabel: t({
        id: "filter-bulk.clear-filters-label",
        message: "Clear filters",
        comment: "Button that removes every applied filter. Filter is a noun.",
      }),
      resultCount: (total, nouns) =>
        i18n._({
          id: "filter-bulk.result-count",
          message: "{count, number} {noun}",
          comment:
            "Number of items in the list, shown at the end of the toolbar, for example 1,204 versions. The noun placeholder is the name of the items already in the right plural form.",
          values: { count: total, noun: nounFor(total, nouns) },
        }),
      noResults: (noun) =>
        t({
          id: "filter-bulk.no-results",
          message: `No ${{ noun }} match the filters.`,
          comment:
            "Shown at the end of the toolbar when the filters match nothing. The noun placeholder is the plural name of the items, for example versions.",
        }),
      appliedToast: (done, count, nouns) =>
        i18n._({
          id: "filter-bulk.applied-toast",
          message: "{done} {count, number} {noun}",
          comment:
            "Notification after a bulk action finished. The done placeholder is the past tense of the action, for example Allowed, then the number and name of the items, so the result reads Allowed 3 versions.",
          values: { done, count, noun: nounFor(count, nouns) },
        }),
      skippedToast: (skipped, already) =>
        i18n._({
          id: "filter-bulk.skipped-toast",
          message:
            "{skipped, plural, one {# was already {already}} other {# were already {already}}}",
          comment:
            "Notification part for items a bulk action left alone. The already placeholder is a past participle, for example blocked, so the result reads 2 were already blocked.",
          values: { skipped, already },
        }),
      undoLabel: t({
        id: "filter-bulk.undo-label",
        message: "Undo",
        comment:
          "Button in a notification that reverses the bulk action that just finished.",
      }),
      failedAlert: (failed, nouns) => {
        const noun = nounFor(failed, nouns);
        return t({
          id: "filter-bulk.failed-alert",
          message: `Couldn’t update ${{ failed: formatCount(failed) }} ${{ noun }}`,
          comment:
            "Title of the alert shown when a bulk action failed for some items. The noun placeholder is the name of the items already in the right plural form.",
        });
      },
      retryLabel: t({
        id: "filter-bulk.retry-label",
        message: "Try again",
        comment:
          "Button that repeats a bulk action on the items it failed for.",
      }),
      confirmTitle: (verb, count, nouns) => {
        const noun = nounFor(count, nouns);
        return t({
          id: "filter-bulk.confirm-title",
          message: `${{ verb }} ${{ count: formatCount(count) }} ${{ noun }}?`,
          comment:
            "Title of the dialog that confirms a bulk action. The verb placeholder is the action’s verb, for example Block, so the result reads Block 3 versions?",
        });
      },
      confirmLabel: (verb, count, nouns) =>
        i18n._({
          id: "filter-bulk.confirm-label",
          message: "{verb} {count, number} {noun}",
          comment:
            "Button that carries out the bulk action in its confirmation dialog. The verb placeholder is the action’s verb, for example Block, so the result reads Block 3 versions.",
          values: { verb, count, noun: nounFor(count, nouns) },
        }),
      cancelLabel: t({
        id: "filter-bulk.cancel-label",
        message: "Cancel",
        comment: "Button that closes the confirmation dialog without acting.",
      }),
      filtersLabel: t({
        id: "filter-bulk.filters-label",
        message: "Filter and sort",
        comment:
          "Accessible name of the toolbar that holds the search, filters and sort. Filter is a verb here.",
      }),
    }),
    [t, i18n],
  );
}
