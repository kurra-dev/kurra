import { formatNumber } from "@/lib/i18n";

// Copy for the Organization Activity page. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const activityMessages = {
  pageTitle: "Activity",
  documentTitle: "Activity | kurra",
  routeKey: "organization/activity",
  description:
    "Every action recorded across every tenant of this organization, plus organization-level changes. Newest first.",
  tableLabel: "Activity events",
  resultsHeading: "Events",

  // Columns, in the order an auditor reads a row: when, what, who, on what, where, and the detail.
  colTime: "Time",
  colAction: "Action",
  colActor: "Actor",
  colResource: "Resource",
  colTenant: "Tenant",
  colDetails: "Details",
  organizationLevel: "Organization",
  systemActor: "System",

  // Row detail.
  detailTime: "Time",
  detailRaw: "Raw value",
  detailAction: "Action",
  detailActor: "Actor",
  detailActorId: "Actor ID",
  detailTenant: "Tenant",
  detailTenantId: "Tenant ID",
  detailOrganizationId: "Organization ID",
  detailResource: "Resource",
  detailDetails: "Details",
  copyActor: "Copy actor",
  copyActorId: "Copy actor ID",
  copyTenantId: "Copy tenant ID",
  copyOrganizationId: "Copy organization ID",
  rowLabel: (action: string, when: string) => `${action}, ${when}`,

  // Filters.
  filtersLabel: "Filter activity",
  filterTenant: "Tenant",
  filterUser: "User",
  filterAction: "Action",
  filterPeriod: "Period",
  anyValue: "Any",
  allTenants: "All tenants",
  allUsers: "All users",
  allActions: "All actions",
  searchTenants: "Search tenants",
  searchUsers: "Search users",
  searchActions: "Search actions",
  noOptions: "Nothing to choose yet",
  periodChip: (from: string | null, to: string | null) =>
    from && to
      ? `Period: ${from} to ${to}`
      : from
        ? `Period: since ${from}`
        : `Period: until ${to ?? ""}`,
  periodChipPreset: (label: string) => `Period: ${label}`,
  refreshAction: "Refresh",
  chip: (label: string, value: string) => `${label}: ${value}`,

  // States.
  errorMessage: "Could not load activity. Try again in a moment.",
  emptyTitle: "No activity in the last 24 hours",
  emptyDescription:
    "Nothing was recorded in this period. Choose a longer one to see older events.",
  emptyAction: "Show the last 30 days",
  noMatchTitle: "No activity matches these filters",
  mergedNotice: (shown: number, streams: number) =>
    `Showing the newest ${formatNumber(shown)} events across ${streams} filter combinations. Older events and paging need one value per filter.`,
  resultAnnouncement: (count: number, more: boolean) =>
    `${plural(count, "event", "events")}${more ? ", more available" : ""}`,
  rangeLabel: "Activity pages",

  // Access.
  noPermissionTitle: "Activity is limited to organization owners",
  noPermissionDescription:
    "Viewing the trail needs the `audit:read` permission and the owner role in this organization.",
  noPermissionAction: "Request access",
  noPermissionReason: "Ask an organization owner to grant you access.",

  // Export.
  exportAction: "Export",
  exportLockedReason:
    "Audit export is an enterprise feature. It is not included in this plan.",
  exportTitle: "Export activity",
  exportDescription:
    "Download the audit trail as a file, for evidence or a log pipeline. The file holds every matching event, not only the rows on this page.",
  exportFormatLabel: "Format",
  exportFormatNdjson: "NDJSON",
  exportFormatNdjsonHelp:
    "One JSON object per line. Best for scripts and log pipelines.",
  exportFormatCsv: "CSV",
  exportFormatCsvHelp: "Opens in a spreadsheet.",
  exportScopeLabel: "Events to include",
  exportScopeFiltered: "Events matching the current filters",
  exportScopeFilteredHelp: (period: string, others: number) =>
    others === 0
      ? `${period}.`
      : `${period}, and ${plural(others, "other filter", "other filters")}.`,
  exportMultiReason:
    "This server's export takes one value per filter. Narrow each filter to one value, or export all events.",
  exportScopeAll: "All events in this organization",
  exportScopeAllHelp: "Ignores the period and every other filter on this page.",
  exportCancel: "Cancel",
  exportDownload: "Download",
  exportPreparing: "Preparing the export. The file downloads when it is ready.",
  exportDone: (filename: string) => `Downloaded ${filename}`,
  exportFailed: (reason: string) => `Could not export activity. ${reason}`,
  exportFailedFallback: "Try again in a moment.",
  exportForbidden: "You do not have access to export activity.",
  exportFilenameFallback: (orgID: string, format: string) =>
    `audit-events-org-activity-${orgID}.${format}`,
} as const;
