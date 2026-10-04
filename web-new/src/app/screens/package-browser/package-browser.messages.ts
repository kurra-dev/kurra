import { formatNumber } from "@/lib/i18n";

// Copy for the Search page. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const packageBrowserMessages = {
  pageTitle: "Search",
  // Used when the long one would be clipped (narrow widths): the field keeps its accessible name either way.
  searchPlaceholderShort: "Search packages",
  searchLabel: "Search packages",
  searchPlaceholder: "Search packages, or filter with ecosystem:npm",
  filtersLabel: "Filter by ecosystem",
  resultsLabel: "Packages",
  ecosystemFilter: "Ecosystem",
  ecosystemAny: "Any ecosystem",
  prompt: "Search for a package, or pick an ecosystem.",
  searching: "Searching",
  // "50+" while more pages exist: the count is what is loaded so far.
  resultCount: (count: number, more = false) =>
    plural(count, "package", "packages").replace(/^(\S+)/, more ? "$1+" : "$1"),
  countAnnouncement: (count: number) => plural(count, "package", "packages"),
  emptyTitle: "No matching packages",
  emptyDescription:
    "It may not be cached yet. Pull it through your client and it appears here.",
  clearSearch: "Clear search and filters",
  errorMessage: "Could not load packages. Try again in a moment.",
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
