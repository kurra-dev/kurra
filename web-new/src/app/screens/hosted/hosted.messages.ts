import { formatNumber } from "@/lib/i18n";

// Copy for Registry > Hosted. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const hostedMessages = {
  pageTitle: "Hosted",
  documentTitle: "Hosted | kurra",
  routeKey: "registry/hosted",
  description: (tenant: string) =>
    `Registries ${tenant} publishes to directly. Your CI and teams push packages to kurra, which stores them in the tenant's bucket and serves them back to clients.`,

  // Gates and licence.
  noPermissionTitle: "You can't view hosted registries",
  noPermissionDescription:
    "Seeing the hosted registries of this tenant needs the `upstreams:read` permission.",
  noPermissionAction: "Request access",
  noPermissionReason: "Ask a tenant admin for the Admin role.",
  needsAdmin: "Requires registries:admin",
  needsHardDelete: "Requires registries:hard_delete",
  licenseTitle: "Hosted registries aren't included in this plan",
  licenseDescription:
    "Existing hosted registries stay readable, and you can remove, restore and purge them and release their names. Creating one, publishing to one and changing strict mode or reserved names need a plan that includes hosted registries.",
  licenseReason:
    "Hosted registries are not included in this plan. Ask an organization owner to upgrade.",

  // Actions.
  addAction: "Create hosted registry",
  refreshAction: "Refresh",

  // Tabs.
  tabsLabel: "Hosted registries",
  tabRegistries: "Registries",
  tabNames: "Ever-hosted names",

  // Toolbar and table.
  filtersLabel: "Filter hosted registries",
  searchLabel: "Search hosted registries",
  searchPlaceholder: "Search name, slug or address",
  filterEcosystem: "Ecosystem",
  filterState: "Show",
  chip: (label: string, value: string) => `${label}: ${value}`,
  searchChip: (q: string) => `Search: ${q}`,
  tableLabel: "Hosted registries",
  resultsHeading: "Hosted registries",
  rowLabel: (name: string, ecosystem: string) => `${name}, ${ecosystem}`,
  colStatus: "Status",
  colName: "Name",
  colEcosystem: "Ecosystem",
  colAddress: "Publish and install at",
  colStrict: "Strict mode",
  colRetention: "Retention",
  colCreated: "Created",
  colActions: "Actions",
  strictOn: "On",
  strictOff: "Off",
  retentionCell: (days: number) => plural(days, "day", "days"),
  stateOptions: { active: "Active", removed: "Removed", purged: "Purged" },
  resultAnnouncement: (n: number) =>
    n === 0
      ? "No hosted registries match"
      : `${plural(n, "hosted registry", "hosted registries")} shown`,
  nameResultAnnouncement: (n: number) =>
    n === 0 ? "No names match" : `${plural(n, "name", "names")} shown`,

  // Storage.
  storageTitle: "Stored in your bucket",
  storageDescription: (bucket: string) =>
    `Everything published is kept in the tenant's bucket ${bucket}, each registry under its own prefix. kurra serves it from there.`,
  storageNoBucketTitle: "No bucket is configured",
  storageNoBucketDescription:
    "Hosted registries keep what you publish in the tenant's bucket. Until one is configured, publishing fails.",
  storageLink: "Configure the bucket",
  storageUnknown:
    "Everything published is kept in the tenant's bucket, each registry under its own prefix.",

  // Empty and error states.
  emptyTitle: "No hosted registries yet",
  emptyDescription:
    "A hosted registry is a registry you publish to: kurra is the origin, not a cache. Your pipelines push internal packages to it with the ecosystem's own client, and your teams install from it. Choose an ecosystem and a slug to create one.",
  emptyLockedDescription:
    "A hosted registry is a registry you publish to: kurra is the origin, not a cache. Your plan doesn't include hosted registries, so you can't create one yet.",
  noMatchTitle: "No hosted registries match these filters",
  loadError: "Couldn't load the hosted registries.",
  partialError: (states: string) =>
    `Couldn't load the ${states} hosted registries.`,
  retry: "Retry",

  // Row and drawer.
  openDetails: "Open details",
  copyAddress: "Copy address",
  copiedAddress: "Copied the address",
  copyFailed: "Couldn't copy. Select the address and copy it by hand.",
  editAction: "Edit hosted registry",
  removeAction: "Remove hosted registry",
  restoreAction: "Restore hosted registry",
  purgeAction: "Purge content",
  closeDrawer: "Close",
  scope: (tenant: string) => `Tenant ${tenant}`,
  drawerDescription:
    "Where clients publish to and install from, how names are guarded, and where it is stored.",
  notFoundTitle: "That hosted registry doesn't exist",
  notFoundDescription:
    "It belongs to another tenant or was purged. Pick one from the list.",
  notFoundAction: "Back to hosted registries",
  factStatus: "Status",
  factEcosystem: "Ecosystem",
  factAddress: "Publish and install at",
  factStrict: "Strict mode",
  factRetention: "Retention",
  factStorage: "Stored at",
  factSlug: "Slug",
  factSettings: "Settings",
  factCreated: "Created",
  factUpdated: "Updated",
  factRemoved: "Removed",
  restorableUntil: "restorable until",
  factId: "ID",
  copyId: "Copy ID",
  slugNote: "Fixed and never reused",
  strictOnDetail:
    "Only names a reservation below covers can be published. Anything else is refused.",
  strictOffDetail:
    "Any name can be published, except a name one of this tenant's mirrors already serves.",
  retentionValue: (days: number) =>
    `Restorable for ${plural(days, "day", "days")} after removal`,
  storagePrefix: (bucket: string | undefined, id: string) =>
    bucket ? `${bucket}/${id}/` : `${id}/`,
  settingValue: (key: string, value: string) => `${key}: ${value}`,
  removedBanner: (days: number) =>
    `This registry is removed and doesn't serve. You can restore it for ${plural(days, "more day", "more days")}.`,
  removedExpiredBanner:
    "This registry is removed and its retention period has ended. It can't be restored and its content is due to be purged.",
  purgedBanner:
    "This registry was purged. Its content is gone and it can't be restored. Its slug stays taken and its names stay in the ever-hosted list.",
  restoreLabel: "Restore registry",
  warningsTitle: "Needs attention",

  // Connect.
  connectTitle: "Publish and install",
  connectLabel: "Client configuration",
  connectNote:
    "Replace the placeholders. The token is a kurra token from Access > Tokens: publishing needs the ecosystem's publish permission.",
  connectUploadNote:
    "This ecosystem has no client push protocol. Packages are uploaded to kurra's admin API, which needs an admin token.",
  connectStrictNote:
    "With strict mode on, reserve the name below before the first publish, or the upload is refused with a 403.",
  hostnameNeedsDomain:
    "Served on its own hostname under the deployment's registry base domain.",

  // Reservations.
  reserveTitle: "Reserved names",
  reserveIntro:
    "A reservation is a name or prefix only this registry may publish. Reservations are unique across the organization, so two registries can't claim the same name.",
  reserveNeedsAdmin: "Listing reservations needs registries:admin.",
  reserveLoadError: "Couldn't load the reservations.",
  reserveEmpty: "Nothing is reserved yet.",
  reserveEmptyStrict:
    "Nothing is reserved yet, and strict mode is on, so nothing can be published.",
  reserveListLabel: "Reserved names",
  reservePatternLabel: "Name or prefix",
  reservePatternHelp: (ecosystem: string) => reservePatternHelp(ecosystem),
  reserveOverrideLabel:
    "Reserve even if a mirror already serves this exact name",
  reserveOverrideHelp:
    "Only for one exact name. The override is recorded in the audit log.",
  reserveAdd: "Reserve",
  reserveAdded: (pattern: string) => `Reserved ${pattern}`,
  reserveAddFailed: (reason: string) => `Couldn't reserve the name. ${reason}`,
  reserveRemove: (pattern: string) => `Remove reservation ${pattern}`,
  reserveRemoved: (pattern: string) => `Removed reservation ${pattern}`,
  reserveRemoveFailed: (pattern: string, reason: string) =>
    `Couldn't remove ${pattern}. ${reason}`,
  reserveRemoveNote:
    "Removing a reservation deletes nothing already published. The ever-hosted list keeps mirrors from serving a published name.",
  reservePatternRequired: "Enter a name or prefix to reserve.",
  reserveWarnings: "The server accepted it with a warning:",
  reserveLoading: "Loading the reservations",
  reserveLicenseNote:
    "Adding a reservation needs a plan that includes hosted registries.",

  // Ever-hosted names.
  namesTitle: "Ever-hosted names",
  namesDescription:
    "Every name ever published to a hosted registry of this tenant. The tenant's mirrors refuse to serve these names, so a public package with the same name can't replace your own (dependency confusion). Releasing a name lets mirrors serve it again.",
  namesTableLabel: "Ever-hosted names",
  namesSearchLabel: "Search names",
  namesSearchPlaceholder: "Search names",
  namesFiltersLabel: "Filter names",
  colName2: "Name",
  colFirstPublished: "First published",
  colFirstRegistry: "First published to",
  colRelease: "Actions",
  unknownRegistry: "A registry that no longer exists",
  namesNeedsAdmin: "Requires registries:admin",
  namesNoPermissionTitle: "You can't view the ever-hosted names",
  namesNoPermissionDescription:
    "Listing the names ever published to a hosted registry needs the `registries:admin` permission.",
  namesEmptyTitle: "No names have been published yet",
  namesEmptyDescription:
    "When anything is published to a hosted registry its name is recorded here, and mirrors stop serving that name.",
  namesNoMatchTitle: "No names match these filters",
  namesLoadError: "Couldn't load the ever-hosted names.",
  namesRowLabel: (name: string, ecosystem: string) => `${name}, ${ecosystem}`,
  releaseAction: "Release name",
  releaseRow: (name: string) => `Release ${name}`,

  // Release dialog.
  releaseTitle: (name: string) => `Release ${name}?`,
  releaseEffectBefore: "This removes ",
  releaseEffectAfter:
    " from the ever-hosted list. Mirrors of this tenant can serve a package of that name again.",
  releaseConsequenceRisk:
    "If a public package has this name, mirrors will serve it. That is the dependency confusion risk the list exists to prevent.",
  releaseConsequenceReservation:
    "A reservation that covers the name keeps denying it until you remove the reservation too.",
  releaseConsequenceAudit:
    "The release is recorded in the audit log with who confirmed it.",
  releaseConfirmNeededTitle: "Versions may still be hosted",
  releaseConfirmNeeded:
    "kurra can't tell that every version was purged from every hosted registry. Purge them first, or release the name anyway.",
  releaseConfirm: "Release name",
  releaseConfirmAnyway: "Release anyway",
  releaseClientImpact:
    "Nothing already published is deleted. Clients can still install what is hosted.",
  releaseFailed: (name: string, reason: string) =>
    `Couldn't release ${name}. ${reason}`,
  released: (name: string) => `Released ${name}`,
  releaseNotFound: "That name is no longer in the list.",
  reasonFallback: "Try again.",
} as const;

function reservePatternHelp(ecosystem: string): string {
  switch (ecosystem) {
    case "npm":
      return "An npm scope such as @acme, or a name or glob.";
    case "maven":
      return "A groupId prefix such as com.acme.";
    case "nuget":
      return "An id prefix such as Acme.";
    case "composer":
      return "A vendor such as acme.";
    case "terraform":
      return "A namespace such as acme.";
    case "go":
      return "A module path prefix such as example.com/acme.";
    case "docker":
      return "A repository name prefix such as team/.";
    case "helm":
      return "A chart name prefix such as acme-.";
    default:
      return "A name, or a glob such as acme-*.";
  }
}

export type HostedMessages = typeof hostedMessages;
