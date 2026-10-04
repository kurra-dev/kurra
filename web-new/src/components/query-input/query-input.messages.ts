import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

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

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useQueryInputMessages(): QueryInputMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      clearLabel: t({
        id: "query-input.clear-label",
        message: "Clear search",
        comment: "Accessible name of the button that empties the search box.",
      }),
      filtersLabel: t({
        id: "query-input.filters-label",
        message: "Filters",
        comment:
          "Accessible name of the list of filter chips typed into the search box. Filters are nouns here.",
      }),
      removeLabel: (chip) =>
        t({
          id: "query-input.remove-label",
          message: `Remove ${chip}`,
          comment:
            "Accessible name of the button that removes one filter chip. The placeholder is the filter as typed, for example ecosystem:npm.",
        }),
      addedAnnouncement: (chip, count) =>
        t({
          id: "query-input.added-announcement",
          message: `Added ${chip}. ${plural(count, {
            one: "The search has # filter.",
            other: "The search has # filters.",
          })}`,
          comment:
            "Announced to screen readers when typing completes a filter chip. The first placeholder is the filter as typed, for example ecosystem:npm. The number is how many filters the search now has.",
        }),
      removedAnnouncement: (chip, count) =>
        t({
          id: "query-input.removed-announcement",
          message: `Removed ${chip}. ${plural(count, {
            one: "The search has # filter.",
            other: "The search has # filters.",
          })}`,
          comment:
            "Announced to screen readers after a filter chip is removed. The first placeholder is the filter as typed. The number is how many filters remain.",
        }),
      editingAnnouncement: (chip) =>
        t({
          id: "query-input.editing-announcement",
          message: `Editing ${chip}.`,
          comment:
            "Announced to screen readers when a filter chip turns back into editable text. The placeholder is the filter as typed.",
        }),
      unknownFilter: (chip) =>
        t({
          id: "query-input.unknown-filter",
          message: `${chip} isn’t a filter, so it’s searched as text.`,
          comment:
            "Warning under the search box. The placeholder is a word the person typed in the form key:value that isn't a known filter.",
        }),
      negationUnsupported: (chip, label) =>
        t({
          id: "query-input.negation-unsupported",
          message: `${label} can’t be excluded, so ${chip} is searched as text.`,
          comment:
            "Warning under the search box when a filter is written with a leading minus but doesn't support exclusion. The first placeholder is the filter's name, for example Size. The second is what was typed, for example -size:1mb.",
        }),
      invalidValue: (chip, label) =>
        t({
          id: "query-input.invalid-value",
          message: `${chip} isn’t valid for ${label}, so it’s searched as text.`,
          comment:
            "Warning under the search box when a filter's value can't be used. The first placeholder is what was typed, for example size:abc. The second is the filter's name, for example Size.",
        }),
    }),
    [t],
  );
}
