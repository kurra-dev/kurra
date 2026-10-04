import { formatNumber } from "@/lib/i18n";

// Copy for the Policies page. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const policiesMessages = {
  pageTitle: "Policies",
  documentTitle: "Policies | kurra",
  routeKey: "compliance/policies",
  description:
    "How this tenant decides what to let through: automatic quarantine and blocking from known vulnerabilities, and which ecosystems are reachable at all. The organization can set a minimum for every tenant.",

  levelLabel: "Policy scope",
  levelTenant: "This tenant",
  levelOrganization: "Organization",

  formTitle: "Enforcement policy",
  tenantChip: (name: string) => `Tenant ${name}`,
  organizationChip: (name: string) => `Organization ${name}`,
  comparisonCaption: (name: string) => `Effective policy for ${name}`,

  // Groups.
  groupEcosystems: "Ecosystem access",
  sourceGroup: (name: string, scope: string) => `${name} (${scope})`,

  // Rows.
  enabledLabel: (source: string) => `${source}: auto-quarantine`,
  enabledHelp:
    "Check each pulled version against known advisories and quarantine or block it. Off means this source is not consulted.",
  quarantineLabel: (source: string) => `${source}: Quarantine at`,
  quarantineHelp:
    "Versions with an advisory at this severity or worse are quarantined for review. Applies only while auto-quarantine is on.",
  blockLabel: (source: string) => `${source}: Block at`,
  blockHelp:
    "Versions with an advisory at this severity or worse are blocked outright. Must be the same as or worse than Quarantine at.",
  floorQuarantineLabel: (source: string) =>
    `${source}: Quarantine at: lowest allowed`,
  floorBlockLabel: (source: string) => `${source}: Block at: lowest allowed`,
  inheritedReason: "Inherited from the organization. Choose Override to edit.",
  lockedReason: "Set by the organization. It cannot be changed here.",
  floorNote: (value: string) => `The organization sets a minimum of ${value}.`,
  floorHelp:
    "Tenants cannot choose a lower severity than this. A tenant's own lower value is raised to it. No minimum leaves tenants free.",
  firstPullLabel: (source: string) => `${source}: block the first pull`,
  firstPullHelp:
    "A version with no stored verdict yet is held back until it has been checked, instead of being served first.",
  failClosedLabel: (source: string) => `${source}: fail closed on check error`,
  failClosedHelp:
    "When the advisory check itself fails, refuse the pull instead of letting it through.",
  ecosystemLabel: (eco: string) => `Allow ${eco}`,
  ecosystemHelp: (eco: string) =>
    `Off stops every pull of ${eco} through this tenant.`,
  ecosystemOrgHelp: (eco: string) =>
    `Off stops every pull of ${eco} in every tenant of the organization, and replaces each tenant's own list.`,
  ecosystemAllowed: "Allowed",
  ecosystemBlocked: "Blocked",
  on: "On",
  off: "Off",

  // Reasons and states.
  readOnlyNoWrite:
    "Your role cannot change tenant policy. It needs the settings:write permission.",
  readOnlyOrgNoWrite:
    "Your role cannot change organization policy. It needs the org_settings:write permission.",
  readOnlyNoRaw:
    "This tenant's own values could not be read, so editing is off to avoid copying inherited values into the tenant.",
  readOnlyViewing: "Read only: switch to this tenant to change its policy.",
  orgUnreadable:
    "Organization values are not visible to your role, so inherited minimums are not shown. The server still enforces them when you save.",
  advisoryLockedTitle: "Vulnerability enforcement is not in your plan",
  advisoryLockedDescription:
    "Auto-quarantine from npm advisories and OSV.dev needs the advisory quarantine entitlement. Ecosystem access still applies.",
  belowMinimum: "Below the organization's minimum.",
  advisoryFeature: "Vulnerability enforcement",
  advisoryLicenseNeed: "the advisory quarantine entitlement",
  advisoryLockedAction: "See plans",
  noPermissionTitle: "You cannot view policy",
  noPermissionDescription:
    "Viewing policy needs the settings:read permission on this tenant. Ask an organization owner to grant it.",
  noPermissionAction: "Request access",
  noPermissionReason:
    "Ask an organization owner for the settings:read permission.",
  loadFailedTitle: "Could not load policy",
  loadFailed: (reason: string) => `Policy could not be loaded. ${reason}`,
  retry: "Try again",
  loading: "Loading policy",

  // Save, confirmation, errors.
  saved: "Policy saved",
  notSaved: "Not saved. Your changes are still here.",
  saveFailed: (reason: string) => `The policy could not be saved. ${reason}`,
  belowFloor: (label: string, floor: string) =>
    `${label} cannot be lower than ${floor}: your organization requires it.`,
  blockBelowQuarantine: (source: string) =>
    `${source}: Block at must be the same as or worse than Quarantine at, otherwise it never applies.`,
  resetFailed: (reason: string) => `Could not reset. ${reason}`,

  weakenTitle: "Weaken enforcement?",
  weakenEffect:
    "These changes let more through or check less. They apply to this tenant as soon as they are saved, and are recorded in the audit log.",
  weakenConfirm: "Save weaker policy",
  weakenScope: (name: string) => `Tenant ${name}`,
  weakenName: (name: string) => name,
  orgTitle: "Change organization policy?",
  orgEffect: (tenants: number) =>
    `These values apply to ${plural(tenants, "tenant", "tenants")} as soon as they are saved, and override any tenant that set its own. The change is recorded in the audit log.`,
  orgConfirm: "Save for all tenants",
  orgScope: (name: string) => `Organization ${name}`,
  changedList: (labels: readonly string[]) => labels.join(", "),
  changedHeading: "Changing",
} as const;
