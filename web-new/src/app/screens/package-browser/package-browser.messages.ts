import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

// All copy for the package search page lives here.
export type PackageBrowserMessages = {
  pageTitle: string;
  searchPlaceholderShort: string;
  searchLabel: string;
  searchPlaceholder: string;
  filtersLabel: string;
  resultsLabel: string;
  ecosystemFilter: string;
  ecosystemAny: string;
  prompt: string;
  searching: string;
  /** "50+" while more pages exist: the count is what is loaded so far. */
  resultCount: (count: number, more?: boolean) => string;
  countAnnouncement: (count: number) => string;
  emptyTitle: string;
  emptyDescription: string;
  clearSearch: string;
  errorTitle: string;
  loadMore: string;
  loadingMore: string;
  allLoaded: (count: number) => string;
  versionCount: (count: number) => string;
  separator: string;
  backToResults: string;
  detailLabel: string;
  accessedJustNow: string;
  accessedAgo: (relative: string) => string;
  accessedExact: (dateTime: string) => string;
};

export function usePackageBrowserMessages(): PackageBrowserMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "package-browser.page-title",
        message: "Search",
        comment:
          "Hidden heading of the page where you search the packages a tenant has cached.",
      }),
      searchPlaceholderShort: t({
        id: "package-browser.search-placeholder-short",
        message: "Search packages",
        comment:
          "Placeholder of the search field, used when the longer one doesn't fit.",
      }),
      searchLabel: t({
        id: "package-browser.search-label",
        message: "Search packages",
        comment: "Accessible name of the package search field.",
      }),
      searchPlaceholder: t({
        id: "package-browser.search-placeholder",
        message: "Search by name, or filter with ecosystem:npm",
        comment:
          "Placeholder of the search field. ecosystem:npm is query syntax typed as shown and must not be translated. Filter is a verb here.",
      }),
      filtersLabel: t({
        id: "package-browser.filters-label",
        message: "Filter by ecosystem",
        comment:
          "Accessible name of the ecosystem choices that narrow the search. Filter is a verb here.",
      }),
      resultsLabel: t({
        id: "package-browser.results-label",
        message: "Packages",
        comment:
          "Accessible name of the list of search results and of the region that holds it.",
      }),
      ecosystemFilter: t({
        id: "package-browser.ecosystem-filter",
        message: "Ecosystem",
        comment:
          "Visible caption before the ecosystem menu above the results. Ecosystem is the kind of registry, such as npm or PyPI.",
      }),
      ecosystemAny: t({
        id: "package-browser.ecosystem-any",
        message: "Any ecosystem",
        comment:
          "Shown in the ecosystem menu when no ecosystem is selected, so results come from every ecosystem.",
      }),
      prompt: t({
        id: "package-browser.prompt",
        message: "Search for a package by name, or select an ecosystem.",
        comment:
          "Instruction under the search field before anything is searched.",
      }),
      searching: t({
        id: "package-browser.searching",
        message: "Searching packages",
        comment: "Status line while search results load.",
      }),
      resultCount: (count, more = false) =>
        more
          ? t({
            id: "package-browser.result-count-more",
            message: plural(count, {
              one: "#+ package",
              other: "#+ packages",
            }),
            comment:
              "Count above the results when more pages can be loaded, so the number is what is loaded so far. For example 50+ packages.",
          })
          : t({
            id: "package-browser.result-count",
            message: plural(count, { one: "# package", other: "# packages" }),
            comment: "Count of packages above the results.",
          }),
      countAnnouncement: (count) =>
        t({
          id: "package-browser.count-announcement",
          message: plural(count, {
            one: "# package matches",
            other: "# packages match",
          }),
          comment:
            "Announced to screen readers after a search finishes with results.",
        }),
      emptyTitle: t({
        id: "package-browser.empty-title",
        message: "No matching packages",
        comment: "Title when a search finds nothing.",
      }),
      emptyDescription: t({
        id: "package-browser.empty-description",
        message:
          "kurra lists packages it has cached. A package appears here after a client first requests it through a registry.",
        comment: "Body when a search finds nothing. kurra is the product name.",
      }),
      clearSearch: t({
        id: "package-browser.clear-search",
        message: "Clear search and filters",
        comment:
          "Button that empties the search field, including any ecosystem choices written in it. Clear is a verb; filters is a noun.",
      }),
      errorTitle: t({
        id: "package-browser.error-title",
        message: "Couldn't load packages",
        comment:
          "Title of the error shown when the package search fails. The reason follows it.",
      }),
      loadMore: t({
        id: "package-browser.load-more",
        message: "Load more packages",
        comment: "Button that loads the next page of search results.",
      }),
      loadingMore: t({
        id: "package-browser.loading-more",
        message: "Loading more packages",
        comment: "Label of the load more button while the next page loads.",
      }),
      allLoaded: (count) =>
        t({
          id: "package-browser.all-loaded",
          message: plural(count, {
            one: "Showing all # package",
            other: "Showing all # packages",
          }),
          comment: "Shown after the last page of results has loaded.",
        }),
      versionCount: (count) =>
        t({
          id: "package-browser.version-count",
          message: plural(count, { one: "# version", other: "# versions" }),
          comment: "Number of cached versions of a package, in a result row.",
        }),
      separator: "·",
      backToResults: t({
        id: "package-browser.back-to-results",
        message: "Back to results",
        comment:
          "Button on narrow screens that leaves the package details and shows the results again.",
      }),
      detailLabel: t({
        id: "package-browser.detail-label",
        message: "Package details",
        comment:
          "Accessible name of the region that shows the selected package.",
      }),
      accessedJustNow: t({
        id: "package-browser.accessed-just-now",
        message: "Last accessed just now",
        comment:
          "In a result row: the package was last requested less than a minute ago.",
      }),
      accessedAgo: (relative) =>
        t({
          id: "package-browser.accessed-ago",
          message: `Last accessed ${{ relative }}`,
          comment:
            "In a result row. The placeholder is a relative time such as 5 minutes ago.",
        }),
      accessedExact: (dateTime) =>
        t({
          id: "package-browser.accessed-exact",
          message: `${{ dateTime }} UTC`,
          comment:
            "Tooltip on a relative time: the exact moment, written in UTC. The placeholder is a date and time.",
        }),
    }),
    [t],
  );
}

export type ColdStartMessages = {
  loadError: string;
  bucketTitle: string;
  bucketBody: string;
  bucketAction: string;
  bucketAskOwner: string;
};

export function useColdStartMessages(): ColdStartMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      loadError: t({
        id: "package-browser.cold-start.load-error",
        message: "Couldn't check this tenant's setup. Try again.",
        comment:
          "Error in the first-use checklist when checking the tenant's registries, tokens or bucket fails. A tenant is a team or business unit.",
      }),
      bucketTitle: t({
        id: "package-browser.cold-start.bucket-title",
        message: "No storage bucket connected",
        comment:
          "Title of a warning on the first-use page. A bucket is the object storage where cached packages are kept.",
      }),
      bucketBody: t({
        id: "package-browser.cold-start.bucket-body",
        message:
          "kurra keeps cached packages in a storage bucket. Connect an S3-compatible bucket for this tenant.",
        comment:
          "Body of the missing bucket warning. kurra is the product name.",
      }),
      bucketAction: t({
        id: "package-browser.cold-start.bucket-action",
        message: "Connect bucket",
        comment: "Button that opens the tenant's bucket settings.",
      }),
      bucketAskOwner: t({
        id: "package-browser.cold-start.bucket-ask-owner",
        message:
          "The bucket is set on the tenant's page under Organization, which needs an organization role. An organization owner can connect it or grant you a role.",
        comment:
          "Shown in the missing bucket warning to someone without an organization role, instead of the button. Organization is the name of a menu section. Owner is an organization role.",
      }),
    }),
    [t],
  );
}
