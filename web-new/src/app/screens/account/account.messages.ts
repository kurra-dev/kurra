import { formatNumber } from "@/lib/i18n";

// Copy for the Account page. No literal text lives in the components.
const plural = (n: number, one: string, many: string) =>
  `${formatNumber(n)} ${n === 1 ? one : many}`;

export const accountMessages = {
  pageTitle: "Account",
  documentTitle: "Account | kurra",
  routeKey: "account",
  description:
    "Your profile, how this console looks for you, and the ways you sign in: personal tokens and browser sessions.",

  // Section headings double as the anchor list's labels (ANC-01: the link equals the heading).
  sectionProfile: "Profile",
  sectionAppearance: "Appearance",
  sectionTokens: "Personal tokens",
  sectionSessions: "Sessions",
  sectionActivity: "Recent activity",

  // Profile.
  profileLabel: "Profile details",
  profileNote:
    "Your name, username and picture come from the account you sign in with. Change them there; kurra shows them as they are.",
  termName: "Name",
  termUsername: "Username",
  termRole: "Role",
  termUserId: "User ID",
  termOrganization: "Organization",
  termTenant: "Current tenant",
  copyUserId: "Copy user ID",
  fallbackName: "You",

  // Appearance: both settings live in this browser and apply at once (SET-01: immediate rows, no Save).
  appearanceLabel: "Appearance settings",
  themeLabel: "Theme",
  themeDescription:
    "Light, dark, or follow your device. Saved in this browser.",
  themeControlLabel: "Theme",
  themeLight: "Light",
  themeDark: "Dark",
  themeSystem: "System",
  themeAnnouncement: (value: string) => `Theme set to ${value}`,
  zoneLabel: "Time zone",
  zoneDescription:
    "How times are drawn here. The exact UTC time is one hover away. Saved in this browser.",
  zoneLocalLabel: (name: string) => `Browser time zone (${name})`,
  zoneUtcLabel: "UTC",
  zonePlaceholder: "Search time zones",
  zoneAnnouncement: (value: string) => `Time zone set to ${value}`,

  // Personal tokens.
  tokensLabel: "Personal tokens",
  tokensDescription: (organization: string) =>
    `Tokens that act as you, in every tenant of ${organization} where you have access. A token always carries your current permissions and follows any change to your role.`,
  createToken: "Create token",
  tokensTableLabel: "Personal tokens",
  colName: "Name",
  colTenant: "Tenant",
  colRole: "Role",
  colCreated: "Created",
  colLastUsed: "Last used",
  colExpires: "Expires",
  colActions: "Actions",
  never: "Never",
  expired: "Expired",
  expiresSoon: "Expires soon",
  revoke: "Revoke",
  revokeName: (name: string) => `Revoke ${name}`,
  tokensEmptyTitle: "No personal tokens yet",
  tokensEmptyDescription:
    "Create a token to sign a script or a command line client in as you.",
  tokensError: "Could not load your tokens.",
  retry: "Try again",

  // Create token dialog.
  createTitle: "Create personal token",
  createSubmit: "Create token",
  createNameLabel: "Name",
  createNameDescription:
    "What it is for, so you can tell tokens apart later. For example: my laptop.",
  createNameRequired: "Enter a name. Try my laptop.",
  createScope: (tenant: string) => `Tenant ${tenant}`,
  revealTitle: "Token created",
  revealScope: "Same as your account",
  summaryName: "Name",
  summaryPermissions: "Permissions",
  summaryExpires: "Expires",
  revealNotice:
    "This token is shown only once. Copy it now and store it securely.",
  revealDoneReason: "Confirm above to enable Done",
  tokenCreated: (name: string) => `Created token ${name}`,

  // Revoke token.
  revokeTokenTitle: (name: string) => `Revoke token ${name}`,
  revokeTokenEffectBefore: "Anything still using ",
  revokeTokenEffectAfter:
    " stops working on its next request. This cannot be undone.",
  revokeTokenClientImpact: "Clients using it fail until given a new token.",
  tokenRevoked: (name: string) => `Revoked token ${name}`,
  tokenRevokeFailed: (name: string, reason: string) =>
    `Could not revoke ${name}. ${reason}`,

  // Sessions.
  sessionsLabel: "Browser sessions",
  sessionsDescription:
    "Everywhere you are signed in. Signing out a session only ever affects you.",
  sessionsTableLabel: "Browser sessions",
  colDevice: "Device",
  colIp: "IP address",
  colSignedIn: "Signed in",
  colActive: "Last active",
  thisSession: "This session",
  activeNow: "Active now",
  signOut: "Sign out",
  signOutName: (device: string) => `Sign out ${device}`,
  signOutOthers: "Sign out other sessions",
  signOutOthersTitle: "Sign out all other sessions",
  signOutOthersName: "all other sessions",
  signOutOthersEffectBefore: "This signs out ",
  signOutOthersEffectAfter:
    " now. Every browser except this one has to sign in again.",
  otherSessionsCount: (n: number) =>
    `${formatNumber(n)} other ${n === 1 ? "session" : "sessions"}`,
  signOutOthersScope: "Your account",
  signOutOthersConfirm: "Sign out other sessions",
  sessionSignedOut: (device: string) => `Signed out ${device}`,
  sessionSignOutFailed: (reason: string) => `Could not sign out. ${reason}`,
  othersSignedOut: "Signed out all other sessions",
  othersSignOutFailed: (reason: string) =>
    `Could not sign out other sessions. ${reason}`,
  sessionsEmptyTitle: "No sessions to show",
  sessionsEmptyDescription:
    "Sessions are listed for browser sign-ins. A token has no session of its own.",
  sessionsUnavailableTitle: "Sessions are not available",
  sessionsUnavailableDescription:
    "This kurra server does not keep a session list, so there is nothing to review or sign out here.",
  sessionsError: "Could not load your sessions.",
  unknownDevice: "Unknown device",

  // Activity.
  activityLabel: "Recent activity",
  activityDescription:
    "Actions recorded against you across every tenant of your organization, newest first.",
  activityTableLabel: "Your recent activity",
  actionFilterLabel: "Action",
  actionFilterValue: (value: string) => `Action: ${value}`,
  actionAll: "All actions",
  colWhen: "Time",
  colAction: "Action",
  colResource: "Resource",
  colDetails: "Details",
  colActivityTenant: "Tenant",
  loadMore: "Load more",
  activityEmptyTitle: "No activity recorded yet",
  activityEmptyForPeriodTitle: "No activity in this period",
  activityEmptyForPeriodDescription:
    "Nothing was recorded against you in the selected period.",
  activityEmptyForPeriodAction: "Show the last 30 days",
  filterPeriod: "Period",
  periodChip: (label: string) => `Period: ${label}`,
  rowDetailTime: "Time",
  rowDetailAction: "Action",
  rowDetailRaw: "Raw value",
  rowDetailTenant: "Tenant",
  rowDetailResource: "Resource",
  rowDetailDetails: "Details",
  copyResource: "Copy resource",
  activityEmptyDescription:
    "Things you do in kurra, such as creating a token, show up here.",
  activityNoMatchTitle: "No activity matches these filters",
  activityError: "Could not load your activity.",
  activityCount: (n: number, more: boolean) =>
    `${plural(n, "event", "events")} shown${more ? ", more available" : ""}`,
  activityLoaded: (n: number) =>
    `${plural(n, "more event", "more events")} loaded`,
} as const;
