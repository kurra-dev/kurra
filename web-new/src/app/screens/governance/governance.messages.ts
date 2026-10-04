import { formatNumber } from "@/lib/i18n";

// Copy for Compliance > Governance (CC-35: no literal strings in JSX). Sentence case, kurra terms: an "Isolated"
// artifact is the API's quarantine decision, a "Denylisted" one is its block decision.
const count = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const governanceMessages = {
  pageTitle: "Governance",
  documentTitle: "Governance | kurra",
  routeKey: "compliance/governance",
  description: (tenant: string) =>
    `Artifacts manually isolated or denylisted in ${tenant}. Review what is held, release it, or make the decision permanent.`,

  // States
  noPermissionTitle: "You can't view governance",
  noPermissionDescription:
    "Reviewing isolated and denylisted artifacts needs the `governance:read` permission.",
  noPermissionAction: "Request access",
  noPermissionReason:
    "Ask an organization owner for the Auditor role or higher.",
  lockedFeature: "Artifact governance",
  lockedLicense: "Requires Enterprise",
  lockedTitle: "Artifact governance isn't in your plan",
  lockedDescription:
    "Isolate or denylist individual artifacts and review them here. Enterprise plans include it.",
  lockedAction: "Contact sales",
  lockedHref: `mailto:sales@kurra.dev?subject=${encodeURIComponent("Upgrading to unlock Artifact governance")}`,
  loadError: "Couldn't load governance decisions",
  entitlementError: "Couldn't check your plan",

  // Lens and table
  lensLabel: "Decision",
  lensIsolated: "Isolated",
  lensDenylisted: "Denylisted",
  tableLabel: (lens: "quarantine" | "block") =>
    lens === "quarantine" ? "Isolated artifacts" : "Denylisted artifacts",
  resultsHeading: "Artifacts",
  colPackage: "Package",
  colEcosystem: "Ecosystem",
  colVersion: "Version",
  colDecision: "Decision",
  colSetBy: "Set by",
  colSetAt: "Set",
  colActions: "Actions",
  allVersions: "All versions",
  noReason: "No reason recorded",
  automated: "Automated",
  automatedReason: "Automated check",
  rowLabel: (name: string, version?: string) =>
    version ? `${name} ${version}` : `${name}, all versions`,
  verdictIsolated: "Isolated",

  // Empty
  emptyIsolatedTitle: "Nothing is isolated",
  emptyIsolatedDescription:
    "Isolate a package or version from its page and it waits here for review.",
  emptyDenylistedTitle: "Nothing is denylisted",
  emptyDenylistedDescription:
    "Denylisted artifacts are blocked for every client. They are listed here.",
  emptyAction: "Find a package",
  noMatchTitle: "No artifacts match these filters",

  // Filters
  filtersLabel: "Filter artifacts",
  searchLabel: "Search artifacts",
  searchPlaceholder: "Search name, version or reason",
  filterEcosystem: "Ecosystem",
  filterSetBy: "Set by",
  anyValue: "Any",
  chip: (label: string, value: string) => `${label}: ${value}`,
  searchChip: (q: string) => `Search: ${q}`,
  automatedOption: "Automated",
  resultAnnouncement: (n: number, lens: "quarantine" | "block") =>
    `${count(n, "artifact", "artifacts")} ${lens === "quarantine" ? "isolated" : "denylisted"}`,

  // Row actions
  release: "Release",
  releaseName: (name: string) => `Release ${name}`,
  escalate: "Escalate…",
  escalateName: (name: string) => `Escalate ${name} to the denylist`,
  openPackage: "Open package",
  cancel: "Cancel",

  // Single confirmations
  releaseTitle: "Release artifact",
  releaseEffect: (version?: string) =>
    `${version ? ` ${version}` : " (every version)"} is served again on its next fetch.`,
  releaseConfirm: "Release",
  releaseScope: (tenant: string) => `${tenant} only.`,
  escalateTitle: "Escalate to the denylist",
  escalateEffect: (version?: string) =>
    `${version ? ` ${version}` : " (every version)"} is blocked for every client until someone releases it.`,
  escalateConfirm: "Escalate",
  released: (name: string) => `Released ${name}`,
  escalated: (name: string) => `Escalated ${name} to the denylist`,
  restored: (name: string) => `Restored ${name}`,
  releaseFailed: (name: string, why: string) =>
    `Couldn't release ${name}: ${why}`,
  escalateFailed: (name: string, why: string) =>
    `Couldn't escalate ${name}: ${why}`,
  undoFailed: (why: string) => `Couldn't undo: ${why}`,

  // Bulk
  bulkNoun: { one: "artifact", other: "artifacts" },
  bulkRelease: "Release",
  bulkReleased: "Released",
  bulkReleaseEffect: "These artifacts are served again on their next fetch.",
  bulkEscalate: "Escalate",
  bulkEscalated: "Escalated",
  bulkEscalateEffect: "These artifacts are blocked for every client.",
  bulkSkipped: (n: number) =>
    `${count(n, "was", "were")} skipped: automated decisions have no manual override`,
  bulkFailed: (why: string) => `Some changes failed: ${why}`,
  bulkBatchFailed: (why: string) => `None of the changes were applied: ${why}`,
  reasonLabel: "Reason",
  reasonPlaceholder: "Why is this being released?",
  reasonHelp: "Kept in the audit log with who released it. Optional.",
  filtersSummary: (lens: "quarantine" | "block", n: number) =>
    `${lens === "quarantine" ? "Isolated" : "Denylisted"}, ${count(n, "filter", "filters")}`,
  readOnlyHint:
    "Your role can read governance but not change it, so there is nothing to select.",

  // Detail
  detailPackage: "Package",
  detailEcosystem: "Ecosystem",
  detailScope: "Applies to",
  detailScopeAll: "Every version",
  detailScopeOne: (v: string) => `Version ${v}`,
  detailDecision: "Decision",
  detailReason: "Reason",
  detailSetBy: "Set by",
  detailSetAt: "Set",
  detailSource: "Source",
  detailPage: "Package page",
  sourceManual: "Manual override",
  sourceAutomated:
    "Automated: an advisory check blocked it. There is no manual override to release.",
  copyName: "Copy package name",
} as const;
