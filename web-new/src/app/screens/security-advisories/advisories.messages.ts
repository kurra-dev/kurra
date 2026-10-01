// Copy for the Security advisories page. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${n.toLocaleString()} ${n === 1 ? one : many}`;

export const advisoriesMessages = {
  pageTitle: "Security advisories",
  documentTitle: "Security advisories | kurra",
  routeKey: "compliance/security",
  description:
    "Every package version this tenant has cached that has a known advisory on file, with its worst severity and the current decision.",
  tableLabel: "Cached versions with advisories",
  resultsHeading: "Versions with advisories",

  // Columns, in the order a reviewer reads a row: what, how bad, how many, what we did, how fresh.
  colPackage: "Package",
  colEcosystem: "Ecosystem",
  colSeverity: "Worst severity",
  colAdvisories: "Advisories",
  colDecision: "Decision",
  colChecked: "Last checked",
  notEvaluated: "Not evaluated",
  fallbackReason: (severity: string) => `${severity} severity advisory on file`,
  noSeverity: "Unknown",
  severity: {
    info: "Info",
    low: "Low",
    moderate: "Moderate",
    high: "High",
    critical: "Critical",
  } as Record<string, string>,
  rowLabel: (pkg: string, severity: string, count: number) =>
    `${pkg}, ${severity}, ${plural(count, "advisory", "advisories")}`,

  // Row detail.
  detailPackage: "Package",
  detailVersion: "Version",
  detailEcosystem: "Ecosystem",
  detailSeverity: "Worst severity",
  detailCount: "Advisories on file",
  detailChecked: "Last checked",
  detailDecision: "Decision",
  detailAdvisories: "Advisories",
  advisoryLabel: (id: string, title: string | undefined) =>
    title ? `${id}: ${title}` : id,
  advisoryTruncated: (shown: number, total: number) =>
    `Showing ${shown.toLocaleString()} of ${total.toLocaleString()} advisories. The package page lists them all.`,
  detailMatched: "Matched advisories",
  detailReasons: "Why",
  detailNoVerdict: "No automatic verdict is recorded for this version.",
  detailVerdictLoading: "Loading the verdict",
  detailVerdictError: "The verdict details could not be loaded.",
  detailEvaluated: "Evaluated",
  copyCoordinates: "Copy package and version",
  openPackage: "Open package",
  openPackageLabel: (pkg: string) => `Open ${pkg} in Packages`,

  // Filters.
  filtersLabel: "Filter advisories",
  filterEcosystem: "Ecosystem",
  filterSeverity: "Minimum severity",
  filterDecision: "Decision",
  decisionOptions: {
    allow: "Allowed",
    quarantine: "Quarantined",
    block: "Blocked",
    not_evaluated: "Not evaluated",
  } as Record<string, string>,
  filterSeverityShort: "Min. severity",
  anySeverity: "Any",
  refreshAction: "Refresh",
  singleValueNotice: (filters: string[]) =>
    `This server filters by one value per filter, so only the first ${filters.join(" and ").toLowerCase()} value is applied. The list may include more than you chose.`,
  chip: (label: string, value: string) => `${label}: ${value}`,

  // States.
  errorMessage: "Could not load security advisories. Try again in a moment.",
  emptyTitle: "No known advisories",
  emptyDescription:
    "Nothing this tenant has cached currently has a known advisory on file.",
  noMatchTitle: "No cached version matches these filters",
  matchingCount: (n: number) =>
    plural(n, "matching advisory", "matching advisories"),
  resultAnnouncement: (count: number, more: boolean) =>
    `${plural(count, "version", "versions")}${more ? ", more available" : ""}`,
  rangeLabel: "Advisory pages",
  decisionsLockedTitle: "Decisions are not shown",
  decisionsLockedBody:
    "Automatic advisory quarantine is not part of this plan, so no version is evaluated. The advisories themselves are listed in full.",

  // Access.
  noPermissionTitle: "Security advisories need the governance permission",
  noPermissionDescription:
    "Viewing this list needs the `governance:read` permission in this tenant.",
  noPermissionAction: "Request access",
  noPermissionReason: "Ask a tenant admin to grant you access.",
};
