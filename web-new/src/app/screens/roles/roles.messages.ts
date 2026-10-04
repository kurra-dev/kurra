import { formatNumber } from "@/lib/i18n";

// Copy for Access > Roles. No literal text lives in the components (CC-35). Sentence case.
const count = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const rolesMessages = {
  pageTitle: "Roles",
  documentTitle: (page: string) => `${page} | kurra`,
  routeKey: "access/roles",
  description: (tenant: string) =>
    `What each role in ${tenant} can do. The five system roles are fixed; build your own from the permission catalog when they do not fit.`,

  // Header actions.
  createRole: "Create role",
  createNoWrite: "Creating a role needs the `roles:write` permission.",

  // Gates and page states.
  noPermissionTitle: "You can't view roles",
  noPermissionDescription:
    "Viewing roles needs the `roles:read` permission on this tenant.",
  noPermissionAction: "Request access",
  noPermissionReason: "Ask an organization owner for the Admin role.",
  lockedFeature: "Custom roles",
  lockedLicense: "Requires Enterprise",
  lockedTitle: "Roles aren't in your plan",
  lockedDescription:
    "Browse the permission bundle of every role and build your own. Enterprise plans include it.",
  lockedAction: "Contact sales",
  lockedHref: `mailto:sales@kurra.dev?subject=${encodeURIComponent("Upgrading to unlock custom roles")}`,
  loadError: "Couldn't load roles",
  entitlementError: "Couldn't check your plan",
  retry: "Try again",
  loading: "Loading roles",

  // List.
  listLabel: "Roles",
  searchLabel: "Search roles and permissions",
  searchPlaceholder: "Search roles and permissions",
  systemGroup: "System roles",
  customGroup: "Custom roles",
  permissionCount: (n: number) => count(n, "permission", "permissions"),
  memberCount: (n: number, atLeast: boolean) =>
    `${atLeast ? "At least " : ""}${count(n, "member", "members")}`,
  noRoleMatchTitle: "No roles match",
  noRoleMatchDescription: "Try another name or clear the search.",
  clearSearch: "Clear search",
  noCustomRoles: "No custom roles yet.",
  noCustomRolesAction: "Create the first one",
  resultCount: (n: number) => count(n, "role", "roles"),

  // Detail.
  systemTag: "System",
  customTag: "Custom",
  systemNote:
    "A system role is fixed at every plan. To change what it grants, duplicate it as a custom role.",
  detailEmptyTitle: "Pick a role",
  detailEmptyDescription: "Its permissions appear here.",
  notFoundTitle: "That role doesn't exist",
  notFoundDescription:
    "It may have been deleted, or it belongs to another tenant. Pick one from the list.",
  edit: "Edit",
  editNoWrite: "Editing a role needs the `roles:write` permission.",
  duplicate: "Duplicate",
  duplicateNoWrite: "Duplicating a role needs the `roles:write` permission.",
  delete: "Delete role",
  deleteNoWrite: "Deleting a role needs the `roles:write` permission.",
  deleteInUse: (members: number, tokens: number) => {
    const who = [
      members > 0 ? count(members, "member", "members") : null,
      tokens > 0 ? count(tokens, "token", "tokens") : null,
    ]
      .filter(Boolean)
      .join(" and ");
    return `${who} hold${members + tokens === 1 ? "s" : ""} this role. Reassign ${members + tokens === 1 ? "it" : "them"} first.`;
  },
  moreActions: "More actions",
  updated: "Updated",
  created: "Created",
  members: "Members",
  membersUnknown: "Not shown: viewing members needs `users:read`.",
  membersLink: "View members",
  tokens: "Tokens",
  tokenCount: (n: number) => count(n, "token", "tokens"),
  tokensNote: "Tokens that use this role are not counted here.",
  noPermissions: "This role grants nothing.",
  permissionsHeading: "Permissions",
  permissionsFiltered: (n: number) =>
    `Showing the ${count(n, "permission", "permissions")} that match your search.`,
  permissionsFilterPlaceholder: "Filter the catalog",
  grantedCount: (granted: number, total: number) =>
    `${formatNumber(granted)} of ${formatNumber(total)} permissions granted`,
  groupCount: (n: number) => formatNumber(n),
  noPermissionMatchTitle: "No permissions match",
  noPermissionMatchDescription: "Try another word or clear the filter.",
  unknownPermission: "Not in the current catalog.",
  notHeldNote: "You do not hold this one.",

  // Form.
  createTitle: "Create custom role",
  editTitle: (name: string) => `Edit ${name}`,
  createDescription:
    "Name it and choose exactly what it can do. It applies to this tenant only.",
  editDescription:
    "Saving replaces the role's permissions. Everyone holding it gets the change at once.",
  formScope: (tenant: string) => `Tenant ${tenant}`,
  submitCreate: "Create role",
  submitSave: "Save changes",
  nameLabel: "Name",
  nameDescription:
    "Shown wherever a role is picked. Unique in this tenant and different from every system role.",
  descriptionLabel: "Description",
  descriptionHelp: "What this role is for.",
  startFromLabel: "Start from",
  startFromHelp:
    "Copies that role's permissions into the picker. Changing it replaces what is selected.",
  startFromBlank: "Blank (no permissions)",
  startFromSystem: "System roles",
  startFromCustom: "Custom roles",
  nameRequired: "Enter a name for the role.",
  nameTooLong: (max: number) => `Name must be at most ${max} characters.`,
  nameTaken:
    "Another role already uses this name (names are not case-sensitive, and a system role's name cannot be reused).",
  pickerLegend: "Permissions",
  pickerFilterLabel: "Filter the catalog",
  selectedSummary: (n: number, total: number) =>
    `${formatNumber(n)} of ${formatNumber(total)} selected`,
  groupSelect: "Select all",
  groupSelectLabel: (label: string) => `Select every ${label} permission shown`,
  groupClear: "Clear",
  groupClearLabel: (label: string) => `Clear every ${label} permission shown`,
  groupSummary: (selected: number, total: number) =>
    `${formatNumber(selected)} of ${formatNumber(total)}`,
  diffAgainstSaved: "Compared with the saved role",
  diffAgainstTemplate: (name: string) => `Compared with ${name}`,
  diffNone: "No difference.",
  diffAdded: (n: number) => `${formatNumber(n)} added`,
  diffRemoved: (n: number) => `${formatNumber(n)} removed`,
  writeWithoutRead: (keys: readonly string[]) =>
    `Grants ${keys.join(", ")} without the matching read permission. The role can change what it cannot see.`,
  beyondYours: (keys: readonly string[]) =>
    `You do not hold ${keys.join(", ")} yourself. The server allows granting it; check this is intended.`,
  escalationTitle: "You cannot grant what you do not hold",
  escalationBody: (keys: readonly string[]) =>
    `The server refused ${keys.join(", ")}. Deselect ${keys.length === 1 ? "it" : "them"}, or ask someone who holds ${keys.length === 1 ? "it" : "them"} to save this role.`,
  escalationSummary:
    "Some selected permissions are above your own. See the permissions list.",
  saveFailed: (reason: string) => `The role could not be saved. ${reason}`,
  created_toast: (name: string) => `Created role ${name}`,
  saved_toast: (name: string) => `Saved role ${name}`,

  // Delete.
  deleteTitle: (name: string) => `Delete ${name}?`,
  deleteEffectBefore: "This permanently removes the role ",
  deleteEffectAfter: ". Nobody can be given it again.",
  deleteConsequence: "Deletion is refused while a member or token holds it.",
  deleteConfirm: "Delete role",
  deleteScope: (tenant: string) => `Tenant ${tenant}`,
  deleted: (name: string) => `Deleted role ${name}`,
  deleteFailed: (name: string, reason: string) =>
    `${name} could not be deleted. ${reason}`,
  deleteInUseServer:
    "Someone still holds this role. Reassign every member and token off it, then try again.",
} as const;
