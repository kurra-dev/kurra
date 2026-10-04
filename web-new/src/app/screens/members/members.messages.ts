// Copy for Access > Members. No literal text lives in the components.
import { formatNumber } from "@/lib/i18n";

const plural = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const membersMessages = {
  pageTitle: "Members",
  documentTitle: "Members | kurra",
  routeKey: "access/users",
  description: (tenant: string) =>
    `The people who can use ${tenant}, each with one role. A role decides what they can do; sessions and API tokens are separate credentials.`,
  scope: (tenant: string) => `Tenant ${tenant}`,
  you: "You",

  // Gates.
  noPermissionTitle: "You can't view members",
  noPermissionDescription:
    "Seeing the members of this tenant needs the `users:read` permission.",
  noPermissionAction: "Request access",
  noPermissionReason: "Ask a tenant admin for the Admin role.",
  needsWrite: "Requires users:write",
  needsRevoke: "Requires sessions:revoke",
  needsTokensRead: "Requires tokens:read",
  selfRemove: "You can't remove your own account.",
  soleAdminRole: "This is the only admin. Make someone else an admin first.",
  soleAdminRemove: "This is the only admin. Make someone else an admin first.",

  // Actions.
  addAction: "Add member",
  refreshAction: "Refresh",
  retry: "Retry",
  openDetails: "Open details",
  copyEmail: "Copy email",
  copiedEmail: "Copied the email",
  copyFailed: "Couldn't copy. Select the email and copy it by hand.",
  changeRole: "Change role",
  signOutAction: "Sign out everywhere",
  removeAction: "Remove member",
  copyId: "Copy ID",
  copyEmailLabel: "Copy email",

  // Toolbar and table.
  filtersLabel: "Filter members",
  searchLabel: "Search members",
  searchPlaceholder: "Search email or role",
  searchPlaceholderServer: "Search by email",
  filterRole: "Role",
  filterActivity: "Activity",
  activityOptions: {
    recent: "Active in the last 30 days",
    stale: "Inactive for 30 days or more",
    never: "Never active",
  },
  chip: (label: string, value: string) => `${label}: ${value}`,
  searchChip: (q: string) => `Search: ${q}`,
  tableLabel: "Members",
  resultsHeading: "Members",
  rowLabel: (email: string, role: string) => `${email}, ${role || "no role"}`,
  colMember: "Member",
  colRole: "Role",
  colActive: "Last active",
  colAdded: "Added",
  colActions: "Actions",
  colStatus: "Status",
  colSignIn: "Sign-in",
  colSessions: "Sessions",
  colTokens: "API tokens",
  neverActive: "Never",
  noRole: "No role",
  statusActive: "Active",
  statusPending: "Not signed in yet",
  providerLabel: (provider: string) =>
    provider === "github"
      ? "GitHub"
      : provider === "sso"
        ? "SSO"
        : provider.charAt(0).toUpperCase() + provider.slice(1),
  noProviders: "None",
  loadMore: "Load more",
  loadingMore: "Loading more members",
  showingOf: (shown: number) =>
    `Showing ${plural(shown, "member", "members")}; more can be loaded`,
  showingOfTotal: (shown: number, total: number) =>
    `Showing ${formatNumber(shown)} of ${plural(total, "member", "members")}`,
  // Seat limit.
  seats: (used: number, max: number) =>
    `${formatNumber(used)} of ${formatNumber(max)} members`,
  seatsNote: "Pending invites hold a seat.",
  atSeatLimit: (used: number, max: number) =>
    `This organization is at its member limit (${formatNumber(used)} of ${formatNumber(max)}). Remove a member or revoke an invite, or ask for a larger plan.`,
  truncated: (n: number) =>
    `Only the first ${formatNumber(n)} members were read, so this search and these filters may miss some.`,
  resultAnnouncement: (n: number) =>
    n === 0 ? "No members match" : `${plural(n, "member", "members")} shown`,
  loadMoreHint:
    "Search and filters cover the members loaded so far. Load more to widen them.",

  // Empty and error states.
  emptyTitle: "No members yet",
  emptyDescription:
    "Invite someone by their GitHub login, or add them by email. Everyone has exactly one role here, and the first thing to decide is which one.",
  noMatchTitle: "No members match",
  loadError: "Couldn't load members.",
  notFoundTitle: "That member isn't in this tenant",
  notFoundDescription:
    "They may have been removed, or the link points at another tenant.",
  notFoundAction: "Close",

  // Pending invites.
  invitesHeading: "Pending invites",
  invitesDescription:
    "A GitHub login that is pre-authorized to join. The invite is used up the first time that login signs in with GitHub, and expires on its own after 14 days.",
  invitesLabel: "Pending invites",
  colLogin: "GitHub login",
  colInvitedBy: "Invited by",
  colExpires: "Expires",
  expired: "Expired",
  revokeInvite: "Revoke invite",
  revokeInviteTitle: (login: string) => `Revoke the invite for ${login}?`,
  revokeInviteEffect: "They can no longer join this tenant with this invite.",
  revokeInviteConsequence:
    "Anyone already signed in is not affected. Invite them again to restore it.",
  revokeInviteConfirm: "Revoke invite",
  revokedInvite: (login: string) => `Revoked the invite for ${login}`,
  revokeInviteFailed: (login: string, reason: string) =>
    `Couldn't revoke the invite for ${login}. ${reason}`,
  inviteGone: "It was already used or revoked.",
  invitesError: "Couldn't load the pending invites.",
  inviterUnknown: "Removed or not loaded",

  // Drawer.
  drawerDescription: "A member of this tenant.",
  factEmail: "Email",
  factRole: "Role",
  factPermissions: "Permissions",
  viewRole: "See what this role can do",
  roleNotLinked: "The Roles page is not available on this plan.",
  factActive: "Last active",
  activeNote:
    "The later of their latest browser session and API token use, here.",
  factAdded: "Added",
  factId: "Member ID",
  factAccess: "Sign-in and tokens",
  sessionsNote:
    "Signs them out of every browser session in this tenant. API tokens are not touched.",
  tokensHeading: "API tokens attributed to them",
  tokensNone: "None",
  tokensMore: "Only the first tokens were read, so there may be more.",
  tokensLoading: "Loading",
  tokensError: "Couldn't load tokens.",
  tokensNeedRead: "Requires tokens:read",
  tokenItem: (name: string, role: string) => `${name} (${role})`,
  tokenCount: (n: number) => plural(n, "live token", "live tokens"),
  manageTokens: "Manage tokens",
  drawerFooterSession: "Sign out everywhere",
  factName: "Name",
  factStatus: "Status",
  factSignIn: "Signs in with",
  factLastLogin: "Last sign-in",
  neverSignedIn: "Never",
  sessionsHeading: "Active sessions",
  sessionsNone: "No active sessions",
  sessionsLoading: "Loading",
  sessionsError: "Couldn't load sessions.",
  sessionsUnavailable:
    "This deployment doesn't keep browser sessions, so there is nothing to list.",
  sessionCount: (n: number) => plural(n, "session", "sessions"),
  sessionItem: (summary: string) => summary || "Unknown browser",
  sessionSeen: "Last seen",
  sessionStarted: "Signed in",
  sessionCurrent: "This session",
  endSession: "End session",
  endSessionLabel: (summary: string) => `End session: ${summary}`,
  endedSession: "Ended the session",
  endSessionFailed: (reason: string) => `Couldn't end the session. ${reason}`,
  endSessionGone: "It had already ended.",

  // Add dialog.
  addTitle: "Add a member",
  addDescription:
    "Choose how they will be identified. Either way they get one role in this tenant.",
  modeLabel: "How to add",
  modeGithub: "Invite by GitHub",
  modeEmail: "Add by email",
  githubLabel: "GitHub login",
  githubHelp:
    "Their GitHub username. Signing in with GitHub for the first time lands them in this tenant with the role below. No acceptance step; the invite expires after 14 days.",
  emailLabel: "Email",
  emailHelp:
    "Creates the member now, without sending anything. They can use kurra once an identity with this email signs in, or when you attribute a token to them.",
  roleLabel: "Role",
  systemGroup: "System roles",
  customGroup: "Custom roles",
  customTag: "Custom",
  roleHelp: "Starts at read-only, the least access. Change it any time.",
  githubRequired: "Enter a GitHub login",
  githubInvalid: "Use letters, digits and single hyphens, up to 39 characters",
  emailRequired: "Enter an email address",
  emailInvalid: "Enter an email address like person@example.com",
  emailTooLong: (max: number) => `At most ${max} characters`,
  alreadyMember: "Already a member of this tenant",
  alreadyInvited: "This login already has a pending invite",
  addSubmitGithub: "Send invite",
  addSubmitEmail: "Add member",
  invited: (login: string) => `Invited ${login}`,
  addedMember: (email: string) => `Added ${email}`,
  addFailed: (reason: string) => `Couldn't add the member. ${reason}`,
  quotaExceeded:
    "This organization has reached its member limit. Remove a member or revoke an invite first, or ask for a larger plan.",
  addForbidden: "You don't have permission to add members.",
  roleNotSet: (email: string) =>
    `${email} was added with read-only access, but their role couldn't be set. Change it from their details.`,
  roleInvalid: "That role isn't available in this tenant",
  roleBeyondYou: "That role has permissions you don't hold yourself",
  escalationGrant: (keys: readonly string[]) =>
    keys.length
      ? `You can't grant a role with permissions you don't hold: ${keys.slice(0, 5).join(", ")}${keys.length > 5 ? ", and more" : ""}.`
      : "You can't grant a role with permissions you don't hold.",
  escalationModify: (keys: readonly string[]) =>
    keys.length
      ? `Their role has permissions you don't hold (${keys.slice(0, 5).join(", ")}${keys.length > 5 ? ", and more" : ""}), so you can't change or remove them.`
      : "Their role has permissions you don't hold, so you can't change or remove them.",

  // Change role dialog.
  changeRoleTitle: (email: string) => `Change role for ${email}`,
  changeRoleDescription: "A member has exactly one role.",
  changeRoleSubmit: "Change role",
  changedRole: (email: string, role: string) => `${email} is now ${role}`,
  roleUnchanged: "Choose a different role",
  changeRoleFailed: (reason: string) => `Couldn't change the role. ${reason}`,
  changeRoleGone: "They are no longer a member of this tenant.",
  selfRoleWarning:
    "This is your own account. If the new role has less access you may lose this page.",
  signOutAdvice:
    "Sessions that are already open may keep the old role until they end. Use Sign out everywhere to end them now.",
  roleChangeEffect:
    "The new role applies to their open sessions on their next request. API tokens attributed to them here that carry permissions the new role lacks are revoked.",
  currentRole: (role: string) => `Currently ${role}`,

  // Sign out.
  signOutTitle: (email: string) => `Sign ${email} out everywhere?`,
  signOutEffect:
    "Every browser session they have in this tenant ends now. They can sign in again unless they are removed.",
  signOutConsequence: "Their API tokens keep working.",
  signOutConfirm: "Sign out",
  signedOut: (email: string) => `Signed ${email} out everywhere`,
  signOutFailed: (reason: string) => `Couldn't sign them out. ${reason}`,
  signOutUnavailable:
    "Signing out isn't available on this deployment (no browser sessions are kept).",
  signOutSelf: "This is your own account: you will be signed out too.",

  // Remove.
  removeTitle: (email: string) => `Remove ${email}?`,
  removeEffectBefore: "This removes ",
  removeEffectAfter: " from this tenant. They lose access here right away.",
  removeConsequences: (own: boolean) => [
    own
      ? "If this is their only tenant in the organization, their account is deleted for good."
      : "If this is their only tenant in the organization, their account is deleted for good; if they belong to another, that access is untouched.",
    "Their sessions and API tokens are not ended by removal. Sign them out first, and revoke their tokens on the Tokens page.",
  ],
  removeConsequencesRevoking: (own: boolean) => [
    own
      ? "If this is their only tenant in the organization, their account is deleted for good."
      : "If this is their only tenant in the organization, their account is deleted for good; if they belong to another, that access is untouched.",
    "Their browser sessions and the API tokens attributed to them in this tenant are revoked with the removal. Nothing in another tenant is touched.",
  ],
  removeAlsoSignOut: "Sign them out everywhere first",
  removeConfirm: "Remove member",
  removed: (email: string) => `Removed ${email}`,
  removeFailed: (reason: string) => `Couldn't remove the member. ${reason}`,
  removeGone: "They are no longer a member of this tenant.",
  removeSelf: "You can't remove your own account.",

  reasonFallback: "Try again.",
  recordedInAudit: "Recorded in the audit log.",
};
