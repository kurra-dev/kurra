// Copy for the Search page. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${n.toLocaleString()} ${n === 1 ? one : many}`;

export const packageBrowserMessages = {
  pageTitle: "Search",
  // Used when the long one would be clipped (narrow widths): the field keeps its accessible name either way.
  searchPlaceholderShort: "Search packages",
  searchLabel: "Search packages",
  searchPlaceholder: "Search packages, or filter with ecosystem:npm",
  filtersLabel: "Filter by ecosystem",
  resultsLabel: "Packages",
  prompt: "Search for a package above, or browse by ecosystem below.",
  tenantHint:
    "If you are a member of multiple tenants, make sure you are searching within the appropriate tenant for your query.",
  searching: "Searching",
  resultCount: (count: number, query: string) =>
    `${plural(count, "result", "results")}${query ? ` for "${query}"` : ""}`,
  countAnnouncement: (count: number) => plural(count, "result", "results"),
  emptyTitle: "No matching packages",
  emptyDescription: "No cached artifact matches that search.",
  clearSearch: "Clear search and filters",
  errorMessage: (detail: string) => `Could not load packages. ${detail}`,
  retry: "Retry",
  loadMore: "Load more",
  loadingMore: "Loading",
  allLoaded: (count: number) =>
    `All ${plural(count, "package", "packages")} shown`,
  versionCount: (count: number) => plural(count, "version", "versions"),
  separator: "\u00b7",
  backToResults: "Back to results",
  detailLabel: "Package detail",
} as const;

export const relativeTimeMessages = {
  justNow: "just now",
  minutes: (n: number) => plural(n, "minute", "minutes") + " ago",
  hours: (n: number) => plural(n, "hour", "hours") + " ago",
  days: (n: number) => plural(n, "day", "days") + " ago",
} as const;

export const coldStartMessages = {
  scopeLabel: "Tenant",
  loadError: "Could not check this tenant's setup.",
  bucketTitle: "No object storage connected",
  bucketBody:
    "Every cached byte lives in an S3-compatible bucket you control. Nothing is cached until one is connected.",
  bucketAction: "Connect bucket",
} as const;
