import { formatNumber } from "@/lib/i18n";

// Copy for Registry > Mirrors. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const mirrorsMessages = {
  pageTitle: "Mirrors",
  documentTitle: "Mirrors | kurra",
  routeKey: "registry/mirrors",
  description: (tenant: string) =>
    `The upstream registries ${tenant} pulls through and caches, one mirror each, for every ecosystem. Clients use the mirror's address; kurra fetches from its upstream.`,

  // Gates.
  noPermissionTitle: "You can't view mirrors",
  noPermissionDescription:
    "Seeing the mirrors of this tenant needs the `upstreams:read` permission.",
  noPermissionAction: "Request access",
  noPermissionReason: "Ask a tenant admin for the Admin role.",
  needsAdmin: "Requires registries:admin",
  needsHardDelete: "Requires registries:hard_delete",

  // Actions.
  addAction: "Add mirror",
  refreshAction: "Refresh",

  // Toolbar and table.
  filtersLabel: "Filter mirrors",
  searchLabel: "Search mirrors",
  searchPlaceholder: "Search name, address or upstream",
  filterEcosystem: "Ecosystem",
  filterState: "Show",
  chip: (label: string, value: string) => `${label}: ${value}`,
  searchChip: (q: string) => `Search: ${q}`,
  tableLabel: "Mirrors",
  resultsHeading: "Mirrors",
  rowLabel: (name: string, ecosystem: string) => `${name}, ${ecosystem}`,
  colStatus: "Status",
  colName: "Name",
  colEcosystem: "Ecosystem",
  colAddress: "Clients use",
  colUpstream: "Upstream",
  colCredential: "Credential",
  colCreated: "Added",
  colActions: "Actions",
  defaultTag: "Default",
  credentialNone: "None",
  credentialMissing: "Missing",
  credentialHidden: "Requires credentials:read",
  stateOptions: {
    active: "Active",
    removed: "Removed",
    purged: "Purged",
  },
  resultAnnouncement: (n: number) =>
    n === 0 ? "No mirrors match" : `${plural(n, "mirror", "mirrors")} shown`,

  // Empty and error states.
  emptyTitle: "No mirrors yet",
  emptyDescription:
    "A mirror pulls a public or private registry through kurra and caches what clients fetch. Add one for each upstream you want to use.",
  emptyRemovedTitle: "No removed mirrors",
  emptyRemovedDescription:
    "Removed mirrors stay restorable for their retention period and are listed here.",
  noMatchTitle: "No mirrors match these filters",
  loadError: "Couldn't load the mirrors.",
  partialError: (states: string) => `Couldn't load the ${states} mirrors.`,
  retry: "Retry",

  // Row and drawer.
  openDetails: "Open details",
  removeAction: "Remove mirror",
  restoreAction: "Restore mirror",
  purgeAction: "Purge content",
  copyAddress: "Copy address",
  copyUpstream: "Copy upstream",
  copyId: "Copy ID",
  copiedAddress: "Copied the address",
  copyFailed: "Couldn't copy. Select the address and copy it by hand.",
  editAction: "Edit mirror",
  closeDrawer: "Close",
  manageCredential: "Manage credentials",
  drawerDescription: "Where this mirror pulls from and how clients reach it.",
  scope: (tenant: string) => `Tenant ${tenant}`,
  notFoundTitle: "That mirror doesn't exist",
  notFoundDescription:
    "It belongs to another tenant or was purged. Pick one from the list.",
  notFoundAction: "Back to mirrors",
  factEcosystem: "Ecosystem",
  factAddress: "Clients connect to",
  factUpstream: "Pulls from",
  factCredential: "Credential",
  factRetention: "Retention",
  factSettings: "Settings",
  factStatus: "Status",
  factAdded: "Added",
  factUpdated: "Updated",
  factRemoved: "Removed",
  restorableUntil: "restorable until",
  allowLoading: "Loading the allowlist",
  factSlug: "Slug",
  factId: "ID",
  slugNote: "Fixed and never reused",
  credentialNoneDetail:
    "No credential is set, so kurra asks the upstream anonymously. A registry that needs a login refuses it.",
  credentialGoneDetail:
    "The mirror references a credential this person can't see or that no longer exists.",
  retentionValue: (days: number) =>
    `Restorable for ${plural(days, "day", "days")} after removal`,
  defaultNote:
    "A default mirror kurra created for this tenant. It can be edited or removed like any other, and a removed default is not created again.",
  connectTitle: "Point a client at it",
  connectLabel: "Client configuration",
  connectNote:
    "Replace the placeholders. The token is a kurra token from Access > Tokens.",
  warningsTitle: "Needs attention",
  settingValue: (key: string, value: string) => `${key}: ${value}`,

  // Removed state.
  removedBanner: (days: number) =>
    `This mirror is removed and doesn't serve. You can restore it for ${plural(days, "more day", "more days")}.`,
  removedExpiredBanner:
    "This mirror is removed and its retention period has ended. It can't be restored and its content is due to be purged.",
  purgedBanner:
    "This mirror was purged. Its content is gone and it can't be restored. Its slug stays taken.",
  restoreLabel: "Restore mirror",

  // Allowlist (enterprise).
  allowTitle: "Allowed networks",
  allowIntro:
    "With no entries any address may use this mirror. Adding the first range restricts it to the listed ranges: requests from anywhere else are refused.",
  allowLockedNote:
    "Your plan doesn't include advanced RBAC, so these entries are stored but not enforced.",
  allowUnavailable:
    "IP allowlists are part of the enterprise edition and aren't available on this server.",
  allowLoadError: "Couldn't load the allowlist.",
  allowEmpty: "No ranges: every address may use this mirror.",
  allowListLabel: "Allowed ranges",
  allowAddLabel: "Add a range",
  allowCidrLabel: "CIDR range",
  allowCidrHelp: "For example 10.0.0.0/8 or 2001:db8::/32.",
  allowCidrInvalid: "Enter a CIDR range such as 10.0.0.0/8.",
  allowAdd: "Add range",
  allowAdded: (cidr: string) => `Allowed ${cidr}`,
  allowAddFailed: (reason: string) => `Couldn't add the range. ${reason}`,
  allowRemove: (cidr: string) => `Remove ${cidr}`,
  allowRemoved: (cidr: string) => `Removed ${cidr}`,
  allowRemoveFailed: (cidr: string, reason: string) =>
    `Couldn't remove ${cidr}. ${reason}`,
  allowLastWarning:
    "This is the last range. Removing it lifts the restriction: every address may use the mirror again.",
  allowFirstWarning:
    "This is the first range. Adding it restricts the mirror to this range, which may lock out your own address.",
  needsAccess: "Requires upstream_access:write",
  reasonFallback: "Try again.",
} as const;

export type MirrorsMessages = typeof mirrorsMessages;
