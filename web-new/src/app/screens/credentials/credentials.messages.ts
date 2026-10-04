// Copy for Registry > Credentials. No literal text lives in the components. Nothing here ever takes a secret value.
const plural = (n: number, one: string, many: string) =>
  `${n.toLocaleString()} ${n === 1 ? one : many}`;

export const credentialsMessages = {
  pageTitle: "Credentials",
  documentTitle: "Credentials | kurra",
  routeKey: "registry/credentials",
  description: (tenant: string) =>
    `The logins ${tenant} uses to pull from private or rate-limited upstream registries. A credential is named once and any number of mirrors can use it. Secrets are write-only: kurra never shows one again.`,
  scope: (tenant: string) => `Tenant ${tenant}`,

  // Gates.
  noPermissionTitle: "You can't view credentials",
  noPermissionDescription:
    "Seeing the credentials of this tenant needs the `credentials:read` permission.",
  noPermissionAction: "Request access",
  noPermissionReason: "Ask a tenant admin for the Admin role.",
  needsWrite: "Requires credentials:write",
  needsRead: "Requires upstreams:read",

  // Actions.
  addAction: "Add credential",
  refreshAction: "Refresh",
  editAction: "Edit credential",
  rotateAction: "Rotate secret",
  deleteAction: "Delete credential",
  openDetails: "Open details",
  copyName: "Copy name",
  copyId: "Copy ID",
  copiedName: "Copied the name",
  copyFailed: "Couldn't copy. Select the name and copy it by hand.",
  closeDrawer: "Close",
  retry: "Retry",

  // Toolbar and table.
  filtersLabel: "Filter credentials",
  searchLabel: "Search credentials",
  searchPlaceholder: "Search name, username or mirror",
  // With the server filtering a long list, it matches the name and description only.
  searchPlaceholderServer: "Search name or description",
  colRotated: "Secret rotated",
  colLastUsed: "Last used",
  neverUsed: "Never used",
  loadMore: "Load more",
  loadingMore: "Loading more credentials",
  showingOf: (shown: number, total: number) =>
    `Showing ${shown.toLocaleString()} of ${plural(total, "credential", "credentials")}`,
  mirrorFallback: (id: string) => `Mirror ${id.slice(0, 8)}`,
  filterScheme: "Scheme",
  filterUse: "Use",
  useOptions: { used: "In use", unused: "Not used" },
  chip: (label: string, value: string) => `${label}: ${value}`,
  searchChip: (q: string) => `Search: ${q}`,
  tableLabel: "Credentials",
  resultsHeading: "Credentials",
  rowLabel: (name: string, scheme: string) => `${name}, ${scheme}`,
  colName: "Name",
  colScheme: "Scheme",
  colUsername: "Username",
  colUsedBy: "Used by",
  colCreated: "Created",
  colUpdated: "Updated",
  colActions: "Actions",
  notUsed: "Not used",
  usageUnknown: "Requires upstreams:read",
  usageFailed: "Couldn't load",
  usageLoading: "Loading",
  copyUsername: "Copy username",
  moreMirrors: (n: number) => `+${n.toLocaleString()} more`,
  moreMirrorsLabel: (n: number, name: string) =>
    `Show all ${plural(n, "mirror", "mirrors")} using ${name}`,
  resultAnnouncement: (n: number) =>
    n === 0
      ? "No credentials match"
      : `${plural(n, "credential", "credentials")} shown`,

  // Empty and error states.
  emptyTitle: "No credentials yet",
  emptyDescription:
    "Mirrors fetch from their upstream anonymously until they have a credential, which private registries refuse and public ones rate-limit. Add one, then pick it on a mirror.",
  noMatchTitle: "No credentials match these filters",
  loadError: "Couldn't load the credentials.",
  usageError:
    "Couldn't load which mirrors use each credential, so deleting is checked by the server only.",
  notFoundTitle: "That credential doesn't exist",
  notFoundDescription:
    "It was deleted or belongs to another tenant. Pick one from the list.",
  notFoundAction: "Back to credentials",

  // Drawer.
  drawerDescription: "How kurra signs in to an upstream, and who uses it.",
  factScheme: "Scheme",
  factUsername: "Username",
  factDescription: "Description",
  factSecret: "Secret",
  secretNote: "Write-only. It is never shown again; rotate it to replace it.",
  factUsedBy: "Used by",
  factCreated: "Created",
  factUpdated: "Updated",
  factRotated: "Secret rotated",
  factLastUsed: "Last used",
  lastUsedNote:
    "To the minute, from real fetches. Checking a credential does not count.",
  factVerify: "Check",
  factId: "ID",

  // Verify.
  verifyHelp:
    "Sends one request to a mirror's upstream with this credential and says whether it was accepted. Nothing is changed or shown of the secret.",
  verifyMirrorLabel: "Mirror to check",
  verifyAction: "Verify credential",
  verifying: "Checking the upstream",
  verifyOne: (mirror: string) => `Checks against ${mirror}.`,
  verifyNoMirror:
    "No active mirror to check against. Pick this credential on a mirror in Registry > Mirrors first.",
  verifyNoMirrorList:
    "Listing mirrors needs the `upstreams:read` permission, and no active mirror is known to use this credential.",
  verifyOkTitle: "The upstream accepted the credential",
  verifyRejectedTitle: "The upstream did not accept the credential",
  verifyUnreachableTitle: "Couldn't reach the upstream",
  verifyStatus: (status: number) => `HTTP ${status}`,
  verifyChecked: "Checked",
  verifyAnnounceOk: (name: string) => `${name}: the upstream accepted it`,
  verifyAnnounceFail: (name: string, message: string) => `${name}: ${message}`,
  verifyTooSoon: "Checked a moment ago. Try again in a few seconds.",
  verifyGone: "That mirror or credential no longer exists. Refresh the list.",
  verifyNotMirror: "That registry can't be checked: it has no upstream URL.",
  verifyFailed: "Couldn't run the check. Try again.",
  usedByNone:
    "No mirror uses it. It is safe to delete, or pick it on a mirror from Registry > Mirrors.",
  usedByUnknown:
    "Which mirrors use it isn't shown without the `upstreams:read` permission.",
  usedByCount: (n: number) => plural(n, "mirror", "mirrors"),
  mirrorRemoved: "Removed",
  mirrorPurged: "Purged",
  schemeHelp: {
    basic: "HTTP Basic: the username and the secret as the password.",
    bearer: "Sends Authorization: Bearer followed by the secret.",
    raw: "Sends the secret as the whole Authorization header value, as Cargo registries expect.",
  },

  // Forms (shared).
  nameLabel: "Name",
  nameHelp: "Shown when you pick it on a mirror. Unique in this tenant.",
  descriptionLabel: "Description",
  descriptionHelp: "Optional. What it is for, or who owns it.",
  schemeLabel: "Scheme",
  usernameLabel: "Username",
  usernameHelp: "Not secret. Basic only.",
  secretLabelBasic: "Password or token",
  secretLabelBearer: "Token",
  secretLabelRaw: "Header value",
  secretHelp:
    "Paste it as the upstream issued it. It is stored encrypted and never shown again.",
  nameRequired: "Enter a name.",
  nameTooLong: (max: number) =>
    `Use at most ${max.toLocaleString()} characters.`,
  nameTaken: "A credential with this name already exists.",
  descriptionTooLong: (max: number) =>
    `Use at most ${max.toLocaleString()} characters.`,
  schemeInvalid: "Pick one of the schemes.",
  usernameRequired: "Enter the username for Basic sign-in.",
  usernameTooLong: (max: number) =>
    `Use at most ${max.toLocaleString()} characters.`,
  secretRequired: "Enter the secret.",
  secretTooLong: (max: number) =>
    `Use at most ${max.toLocaleString()} characters.`,
  reasonFallback: "Try again.",

  // Add.
  addTitle: "Add credential",
  addDescription:
    "Name a login for an upstream registry. Once added, pick it on any mirror.",
  addSubmit: "Add credential",
  added: (name: string) => `Added ${name}`,
  addFailed: (reason: string) => `Couldn't add the credential. ${reason}`,

  // Edit.
  editTitle: (name: string) => `Edit ${name}`,
  editDescription:
    "Change how it is named or how it signs in. The secret is not shown here: use Rotate secret to replace it.",
  editSubmit: "Save changes",
  editNothing: "Nothing changed.",
  edited: (name: string) => `Saved ${name}`,
  editFailed: (reason: string) => `Couldn't save the credential. ${reason}`,
  editGone: "It no longer exists. Refresh the list.",

  // Rotate.
  rotateTitle: (name: string) => `Rotate the secret of ${name}`,
  rotateDescription: (n: number | null) =>
    n === null
      ? "The new secret replaces the old one for every mirror that uses it, on their next fetch. The old secret is discarded and can't be recovered."
      : n === 0
        ? "No mirror uses it yet. The old secret is discarded and can't be recovered."
        : `The new secret replaces the old one for ${plural(n, "mirror", "mirrors")}, on their next fetch. The old secret is discarded and can't be recovered.`,
  rotateSecretLabel: "New secret",
  rotateSubmit: "Rotate secret",
  rotated: (name: string) => `Rotated the secret of ${name}`,
  rotateFailed: (reason: string) => `Couldn't rotate the secret. ${reason}`,
  auditNote: "Recorded in the audit log, without the value.",

  // Delete.
  deleteTitle: (name: string) => `Delete ${name}?`,
  deleteEffectBefore: "This permanently deletes the credential ",
  deleteEffectAfter: " and discards its secret.",
  deleteConsequenceUnused:
    "No mirror uses it, so no fetch changes. You would have to add it again to use it.",
  deleteConsequenceUnknown:
    "Kurra refuses to delete a credential a mirror still uses and lists them, so no fetch is cut off.",
  deleteConsequenceSecret:
    "The secret can't be recovered. Add it again to use it.",
  deleteClientImpact: "Nothing that fetches through kurra is affected.",
  deleteConfirm: "Delete credential",
  deleteFailed: (name: string, reason: string) =>
    `Couldn't delete ${name}. ${reason}`,
  deleted: (name: string) => `Deleted ${name}`,
  deleteGone: "It was already deleted.",

  // Blocked delete.
  blockedTitle: (name: string) => `${name} is in use`,
  blockedDescription: (n: number) =>
    `It can't be deleted while ${plural(n, "mirror uses", "mirrors use")} it. Open each, set its credential to another one or to None, then delete this one.`,
  blockedRemovedNote:
    "Removed mirrors count too: restoring one needs its credential.",
  blockedUnknownMirror: "A mirror this person can't see",
  blockedOpen: "Open",
  blockedMirrorsList: "Mirrors using it",
  blockedClose: "Close",
} as const;

export type CredentialsMessages = typeof credentialsMessages;
