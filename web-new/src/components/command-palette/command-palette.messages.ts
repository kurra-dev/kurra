import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import type { CommandPaletteMessages } from "./command-palette.types";

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useCommandPaletteMessages(): CommandPaletteMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      dialogLabel: t({
        id: "command-palette.dialog-label",
        message: "Command palette",
        comment:
          "Accessible name of the search dialog opened with Ctrl K or Command K. It lists pages to go to, actions and packages.",
      }),
      placeholder: t({
        id: "command-palette.placeholder",
        message: "Go to a page or search packages",
        comment:
          "Placeholder in the palette search field. It is an example of what to type, not a label.",
      }),
      recentLabel: t({
        id: "command-palette.recent-label",
        message: "Recent",
        comment: "Heading of the pages the person visited most recently.",
      }),
      goToLabel: t({
        id: "command-palette.go-to-label",
        message: "Go to",
        comment:
          "Heading of the list of pages the person can open. Here Go to is a verb.",
      }),
      actionsLabel: t({
        id: "command-palette.actions-label",
        message: "Actions",
        comment: "Heading of the list of things the person can run.",
      }),
      packagesLabel: t({
        id: "command-palette.packages-label",
        message: "Packages",
        comment: "Heading of the list of matching packages.",
      }),
      noResults: (query) =>
        t({
          id: "command-palette.no-results",
          message: `No results for ${{ query }}.`,
          comment:
            "Shown when nothing matches what the person typed. The typed text is shown in a monospace font.",
        }),
      noResultsHint: t({
        id: "command-palette.no-results-hint",
        message: "Try a different term.",
        comment: "Suggestion shown after the no results message.",
      }),
      searchPackagesFor: (query) =>
        t({
          id: "command-palette.search-packages-for",
          message: `Search packages for ${{ query }}`,
          comment:
            "Row that opens the Search page with what the person typed. Search is a verb here.",
        }),
      searchContext: t({
        id: "command-palette.search-context",
        message: "Search",
        comment:
          "Small label beside the search packages row. It names the page the row opens, the Search page.",
      }),
      packageSearchUnavailable: t({
        id: "command-palette.package-search-unavailable",
        message:
          "Couldn’t search packages. You can still go to pages and run actions.",
        comment:
          "Error shown when the request for matching packages fails. Pages and actions are listed as usual.",
      }),
      resultCount: (count) =>
        t({
          id: "command-palette.result-count",
          message: plural(count, { one: "# result", other: "# results" }),
          comment:
            "Announced to screen readers after the person types, for example 2 results.",
        }),
      escapeLabel: t({
        id: "command-palette.escape-label",
        message: "Esc",
        comment: "Name of the Escape key as printed on a key cap, in a hint.",
      }),
      navigateHint: t({
        id: "command-palette.navigate-hint",
        message: "Navigate",
        comment:
          "Footer hint after the up and down arrow keys. Moves between results. Verb.",
      }),
      openHint: t({
        id: "command-palette.open-hint",
        message: "Open",
        comment:
          "Footer hint after the Enter key. Opens the highlighted row. Verb.",
      }),
      closeHint: t({
        id: "command-palette.close-hint",
        message: "Close",
        comment: "Footer hint after the Escape key. Closes the palette. Verb.",
      }),
    }),
    [t],
  );
}
