import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

// All copy for the Account page lives here, except the two confirmation sentences that wrap a name in emphasis
// (tokens.tsx and sessions.tsx), which are messages with a component placeholder.
export function useAccountMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "account.page-title",
        message: "Account",
        comment:
          "Heading of the page about the signed-in person's own account.",
      }),
      documentTitle: t({
        id: "account.document-title",
        message: "Account | Kurra",
        comment:
          "Browser tab title of the Account page. Kurra is the product name.",
      }),
      description: t({
        id: "account.description",
        message:
          "Your profile, display preferences, personal tokens, sessions, and recent activity.",
        comment: "Subtitle of the Account page. It lists the page's sections.",
      }),

      // Section headings double as the section list's link labels.
      sectionProfile: t({
        id: "account.section-profile",
        message: "Profile",
        comment: "Heading of the section that shows who you are.",
      }),
      sectionInvitations: t({
        id: "account.section-invitations",
        message: "Invitations",
        comment:
          "Heading of the section that lists invitations to join other organizations or tenants.",
      }),
      sectionAppearance: t({
        id: "account.section-appearance",
        message: "Appearance",
        comment: "Heading of the section for theme, time zone, and language.",
      }),
      sectionTokens: t({
        id: "account.section-tokens",
        message: "Personal tokens",
        comment:
          "Heading of the section that lists tokens you created from Account. A token is a secret that authenticates you to Kurra.",
      }),
      sectionSessions: t({
        id: "account.section-sessions",
        message: "Sessions",
        comment:
          "Heading of the section that lists the browsers you are signed in on.",
      }),
      sectionActivity: t({
        id: "account.section-activity",
        message: "Recent activity",
        comment: "Heading of the section that lists what you did recently.",
      }),

      // Profile.
      profileLabel: t({
        id: "account.profile-label",
        message: "Profile details",
        comment:
          "Accessible name of the panel that shows your name, username, roles, organization, and tenant.",
      }),
      profileNote: t({
        id: "account.profile-note",
        message:
          "Your name, username, and picture come from GitHub or your single sign-on provider. Change them there.",
        comment:
          "Note under the profile details. Single sign-on means OIDC or SAML sign-in.",
      }),
      termName: t({
        id: "account.term-name",
        message: "Name",
        comment: "Label of your display name in the profile details.",
      }),
      termUsername: t({
        id: "account.term-username",
        message: "Username",
        comment: "Label of your sign-in username in the profile details.",
      }),
      termRole: t({
        id: "account.term-role",
        message: "Tenant role",
        comment:
          "Label of your role (a named set of permissions) in the current tenant, in the profile details. A tenant is a team or business unit inside the organization.",
      }),
      termOrgRole: t({
        id: "account.term-org-role",
        message: "Organization role",
        comment:
          "Label of your organization role (owner, auditor or viewer) in the profile details. It is separate from your role in a tenant.",
      }),
      noOrgRole: t({
        id: "account.no-org-role",
        message: "None",
        comment:
          "Value of Organization role in the profile details when you hold no organization role.",
      }),
      termUserId: t({
        id: "account.term-user-id",
        message: "User ID",
        comment:
          "Label of your Kurra user identifier in the profile details. ID means identifier.",
      }),
      termOrganization: t({
        id: "account.term-organization",
        message: "Organization",
        comment:
          "Label of the organization you belong to in the profile details.",
      }),
      termTenant: t({
        id: "account.term-tenant",
        message: "Current tenant",
        comment:
          "Label of the tenant (a team or business unit) this console is showing, in the profile details.",
      }),
      noTenant: t({
        id: "account.no-tenant",
        message: "None",
        comment:
          "Value of Current tenant in the profile details when you are signed in to the organization but work in no tenant.",
      }),
      tokensNeedTenant: t({
        id: "account.tokens-need-tenant",
        message:
          "Personal tokens belong to a tenant, and you're not working in one. Switch to a tenant you belong to, in the top bar, to see and create your tokens.",
        comment:
          "Shown in place of the personal tokens list, and of the create token form, when you are signed in to the organization but work in no tenant. A tenant is a team or business unit inside the organization.",
      }),
      copyUserId: t({
        id: "account.copy-user-id",
        message: "Copy user ID",
        comment:
          "Accessible name of the button that copies your user identifier.",
      }),

      // Appearance.
      appearanceLabel: t({
        id: "account.appearance-label",
        message: "Appearance settings",
        comment:
          "Accessible name of the panel that holds the theme, time zone, and language settings.",
      }),
      themeLabel: t({
        id: "account.theme-label",
        message: "Theme",
        comment:
          "Label of the setting that switches between light and dark colors.",
      }),
      themeDescription: t({
        id: "account.theme-description",
        message:
          "Choose light, dark, or your device's setting. This applies in this browser only.",
        comment: "Helper text under the theme setting.",
      }),
      themeControlLabel: t({
        id: "account.theme-control-label",
        message: "Theme",
        comment: "Accessible name of the three-way choice for the theme.",
      }),
      themeLight: t({
        id: "account.theme-light",
        message: "Light",
        comment: "Theme option for light colors.",
      }),
      themeDark: t({
        id: "account.theme-dark",
        message: "Dark",
        comment: "Theme option for dark colors.",
      }),
      themeSystem: t({
        id: "account.theme-system",
        message: "System",
        comment:
          "Theme option that follows the device's light or dark setting.",
      }),
      themeAnnouncement: (value: string) =>
        t({
          id: "account.theme-announcement",
          message: `Theme set to ${{ value }}`,
          comment:
            "Announced to screen readers after the theme changes. The placeholder is the chosen theme name, such as Dark.",
        }),
      zoneLabel: t({
        id: "account.zone-label",
        message: "Time zone",
        comment:
          "Label of the setting that chooses the time zone times are shown in.",
      }),
      zoneDescription: t({
        id: "account.zone-description",
        message:
          "The time zone used to show times in this console. Hover over or focus a time to see it in UTC. This applies in this browser only.",
        comment:
          "Helper text under the time zone setting. UTC is Coordinated Universal Time and stays UTC.",
      }),
      zoneLocalLabel: (name: string) =>
        t({
          id: "account.zone-local-label",
          message: `Browser time zone: ${{ name }}`,
          comment:
            "Time zone option that uses the browser's own zone. The placeholder is the zone's name, such as Pacific/Auckland.",
        }),
      zoneUtcLabel: t({
        id: "account.zone-utc-label",
        message: "UTC",
        comment:
          "Time zone option for Coordinated Universal Time. Keep the abbreviation UTC.",
      }),
      zonePlaceholder: t({
        id: "account.zone-placeholder",
        message: "Search time zones",
        comment: "Placeholder of the time zone search field.",
      }),
      zoneAnnouncement: (value: string) =>
        t({
          id: "account.zone-announcement",
          message: `Time zone set to ${{ value }}`,
          comment:
            "Announced to screen readers after the time zone changes. The placeholder is the chosen zone's name.",
        }),
      languageLabel: t({
        id: "account.language-label",
        message: "Language",
        comment:
          "Label of the setting that chooses the language the console is written in.",
      }),
      languageDescription: t({
        id: "account.language-description",
        message:
          "The language this console is written in. Dates, times, and numbers follow it. This applies in this browser only.",
        comment: "Helper text under the language setting.",
      }),
      languageBrowserLabel: (name: string) =>
        t({
          id: "account.language-browser-label",
          message: `Browser language: ${{ name }}`,
          comment:
            "Language option that follows the browser's language setting. The placeholder is that language's name in itself, such as English or Deutsch.",
        }),
      languagePlaceholder: t({
        id: "account.language-placeholder",
        message: "Choose a language",
        comment: "Placeholder of the language choice field.",
      }),

      // Personal tokens.
      createToken: t({
        id: "account.create-token",
        message: "Create token",
        comment: "Button that opens the page for creating a personal token.",
      }),
      tokensTableLabel: t({
        id: "account.tokens-table-label",
        message: "Personal tokens",
        comment: "Accessible name of the table of personal tokens.",
      }),
      colName: t({
        id: "account.col-name",
        message: "Name",
        comment: "Column header: the name given to a token.",
      }),
      colTenant: t({
        id: "account.col-tenant",
        message: "Tenant",
        comment: "Column header: the tenant a token belongs to.",
      }),
      colRole: t({
        id: "account.col-role",
        message: "Role",
        comment: "Column header: the role a token has.",
      }),
      colCreated: t({
        id: "account.col-created",
        message: "Created",
        comment: "Column header: when a token was created.",
      }),
      colLastUsed: t({
        id: "account.col-last-used",
        message: "Last used",
        comment: "Column header: when a token last made a request.",
      }),
      colExpires: t({
        id: "account.col-expires",
        message: "Expires",
        comment: "Column header: when a token stops working on its own.",
      }),
      colActions: t({
        id: "account.col-actions",
        message: "Actions",
        comment:
          "Column header of the row actions, in the tables of tokens and sessions.",
      }),
      never: t({
        id: "account.never",
        message: "Never",
        comment:
          "Shown in the Last used column for a token that has never made a request.",
      }),
      noExpiry: t({
        id: "account.no-expiry",
        message: "No expiry",
        comment: "Shown in the Expires column for a token that doesn't expire.",
      }),
      expired: t({
        id: "account.expired",
        message: "Expired",
        comment:
          "Badge beside the expiry time of a token whose expiry has passed.",
      }),
      expiresSoon: t({
        id: "account.expires-soon",
        message: "Expires soon",
        comment:
          "Badge beside the expiry time of a token that expires within 7 days.",
      }),
      revoke: t({
        id: "account.revoke",
        message: "Revoke",
        comment:
          "Row button that starts revoking a token. Revoke means to permanently stop it from working.",
      }),
      revokeName: (name: string) =>
        t({
          id: "account.revoke-name",
          message: `Revoke token ${{ name }}`,
          comment:
            "Accessible name of the row button that starts revoking a token. It must start with the visible word Revoke. The placeholder is the token's name.",
        }),
      tokensEmptyTitle: t({
        id: "account.tokens-empty-title",
        message: "No personal tokens yet",
        comment:
          "Title of the empty state when you have not created any personal token.",
      }),
      tokensEmptyDescription: t({
        id: "account.tokens-empty-description",
        message:
          "Create a token so a script or package manager can authenticate as you.",
        comment: "Body of the empty state of the personal tokens table.",
      }),
      tokensErrorTitle: t({
        id: "account.tokens-error-title",
        message: "Couldn't load personal tokens",
        comment:
          "Title of the error shown when the list of personal tokens fails to load.",
      }),

      // Create token form (the rest of its copy is in tokens.messages.ts).
      createNameLabel: t({
        id: "account.create-name-label",
        message: "Name",
        comment: "Label of the field for the token's name.",
      }),
      createNameDescription: t({
        id: "account.create-name-description",
        message:
          "A name that tells you what the token is for, such as my laptop.",
        comment:
          "Helper text under the token name field. The example name is only an example and can be translated.",
      }),
      createNameRequired: t({
        id: "account.create-name-required",
        message: "Enter a name for the token.",
        comment: "Validation message shown when the token name is empty.",
      }),
      createScope: (tenant: string) =>
        t({
          id: "account.create-scope",
          message: `Tenant ${{ tenant }}`,
          comment:
            "Label of the chip that names the tenant a token belongs to. The placeholder is the tenant's name.",
        }),
      revealTitle: t({
        id: "account.reveal-title",
        message: "Token created",
        comment: "Title of the dialog that shows the new token once.",
      }),
      summaryName: t({
        id: "account.summary-name",
        message: "Name",
        comment: "Label in the new token summary: the token's name.",
      }),
      summaryExpires: t({
        id: "account.summary-expires",
        message: "Expires",
        comment:
          "Label in the new token summary: when the token stops working.",
      }),
      revealNotice: t({
        id: "account.reveal-notice",
        message:
          "This token is shown once. Copy it now and store it somewhere secure, because Kurra can't show it again.",
        comment:
          "Warning above the new token. Kurra keeps only a hash of the token.",
      }),
      revealDoneReason: t({
        id: "account.reveal-done-reason",
        message: "Confirm that you copied the token to finish.",
        comment:
          "Visible reason the Done button isn't ready until the confirmation checkbox is selected.",
      }),
      tokenCreated: (name: string) =>
        t({
          id: "account.token-created",
          message: `Token ${{ name }} created`,
          comment:
            "Notification after a personal token is created. The placeholder is the token's name.",
        }),

      // Revoke token.
      revokeTokenTitle: t({
        id: "account.revoke-token-title",
        message: "Revoke token?",
        comment: "Title of the confirmation for revoking a personal token.",
      }),
      revokeTokenClientImpact: t({
        id: "account.revoke-token-client-impact",
        message:
          "Clients that use this token fail on their next request until you give them a new token.",
        comment: "Consequence line in the revoke token confirmation.",
      }),
      revokeTokenConfirm: t({
        id: "account.revoke-token-confirm",
        message: "Revoke token",
        comment: "Button that confirms revoking a personal token.",
      }),
      tokenRevoked: (name: string) =>
        t({
          id: "account.token-revoked",
          message: `Token ${{ name }} revoked`,
          comment:
            "Notification after a personal token is revoked. The placeholder is the token's name.",
        }),
      tokenRevokeFailed: (name: string, reason: string) =>
        t({
          id: "account.token-revoke-failed",
          message: `Couldn't revoke token ${{ name }}. ${{ reason }}`,
          comment:
            "Error in the revoke token confirmation. The first placeholder is the token's name, the second is a sentence that says why and what to do.",
        }),

      // Sessions.
      sessionsDescription: t({
        id: "account.sessions-description",
        message:
          "Each browser where you're signed in. By default, a session ends after 24 hours idle or 30 days in total.",
        comment:
          "Description under the Sessions heading. A session is a signed-in browser. Idle means no activity.",
      }),
      sessionsTableLabel: t({
        id: "account.sessions-table-label",
        message: "Browser sessions",
        comment: "Accessible name of the table of your sessions.",
      }),
      colDevice: t({
        id: "account.col-device",
        message: "Device",
        comment:
          "Column header: the browser and operating system of a session.",
      }),
      colIp: t({
        id: "account.col-ip",
        message: "IP address",
        comment: "Column header: the network address a session signed in from.",
      }),
      colSignedIn: t({
        id: "account.col-signed-in",
        message: "Signed in",
        comment: "Column header: when a session started.",
      }),
      colActive: t({
        id: "account.col-active",
        message: "Last active",
        comment: "Column header: when a session last made a request.",
      }),
      thisSession: t({
        id: "account.this-session",
        message: "This session",
        comment: "Badge on the row of the session you are using right now.",
      }),
      activeNow: t({
        id: "account.active-now",
        message: "Active now",
        comment:
          "Shown in the Last active column for the session you are using right now.",
      }),
      sessionRevoke: t({
        id: "account.session-revoke",
        message: "Revoke",
        comment:
          "Row button that revokes one session. Revoke means to permanently stop it from working.",
      }),
      sessionRevokeName: (device: string) =>
        t({
          id: "account.session-revoke-name",
          message: `Revoke session on ${{ device }}`,
          comment:
            "Accessible name of the row button that revokes one session. It must start with the visible word Revoke. The placeholder is the browser and system, such as Chrome on macOS.",
        }),
      revokeOthers: t({
        id: "account.revoke-others",
        message: "Revoke other sessions",
        comment:
          "Button that starts revoking every session except the current one.",
      }),
      revokeOthersTitle: t({
        id: "account.revoke-others-title",
        message: "Revoke other sessions?",
        comment: "Title of the confirmation for revoking every other session.",
      }),
      otherSessionsName: t({
        id: "account.other-sessions-name",
        message: "other sessions",
        comment:
          "Names the target of the confirmation for revoking every other session.",
      }),
      otherSessionsCount: (n: number) =>
        t({
          id: "account.other-sessions-count",
          message: plural(n, {
            one: "# other session",
            other: "# other sessions",
          }),
          comment:
            "Number of sessions other than the current one, shown in bold in a confirmation.",
        }),
      revokeOthersScope: t({
        id: "account.revoke-others-scope",
        message: "Your account",
        comment:
          "Label of the chip that says the confirmation affects your own account.",
      }),
      revokeOthersConfirm: t({
        id: "account.revoke-others-confirm",
        message: "Revoke other sessions",
        comment: "Button that confirms revoking every other session.",
      }),
      sessionRevoked: (device: string) =>
        t({
          id: "account.session-revoked",
          message: `Session on ${{ device }} revoked`,
          comment:
            "Notification after one session is revoked. The placeholder is the browser and system, such as Chrome on macOS.",
        }),
      sessionRevokeFailed: (reason: string) =>
        t({
          id: "account.session-revoke-failed",
          message: `Couldn't revoke the session. ${{ reason }}`,
          comment:
            "Notification when revoking one session fails. The placeholder is a sentence that says why and what to do.",
        }),
      othersRevoked: t({
        id: "account.others-revoked",
        message: "Other sessions revoked",
        comment: "Notification after every other session is revoked.",
      }),
      othersRevokeFailed: (reason: string) =>
        t({
          id: "account.others-revoke-failed",
          message: `Couldn't revoke other sessions. ${{ reason }}`,
          comment:
            "Error in the confirmation when revoking other sessions fails. The placeholder is a sentence that says why and what to do.",
        }),
      sessionsEmptyTitle: t({
        id: "account.sessions-empty-title",
        message: "No browser sessions",
        comment: "Title of the empty state of the sessions table.",
      }),
      sessionsEmptyDescription: t({
        id: "account.sessions-empty-description",
        message:
          "Sessions are listed for browser sign-ins only. A token has no session.",
        comment: "Body of the empty state of the sessions table.",
      }),
      sessionsUnavailableTitle: t({
        id: "account.sessions-unavailable-title",
        message: "Sessions aren't available",
        comment: "Title shown when the Kurra server keeps no list of sessions.",
      }),
      sessionsUnavailableDescription: t({
        id: "account.sessions-unavailable-description",
        message:
          "This Kurra server doesn't keep a list of sessions, so there's nothing to review or revoke here.",
        comment: "Body shown when the Kurra server keeps no list of sessions.",
      }),
      sessionsErrorTitle: t({
        id: "account.sessions-error-title",
        message: "Couldn't load sessions",
        comment:
          "Title of the error shown when the list of sessions fails to load.",
      }),
      unknownDevice: t({
        id: "account.unknown-device",
        message: "Unknown device",
        comment: "Shown when a session has no browser or system information.",
      }),
      deviceLabel: (browser: string, system: string) =>
        t({
          id: "account.device-label",
          message: `${{ browser }} on ${{ system }}`,
          comment:
            "Names a session's device. The first placeholder is a browser such as Chrome, the second an operating system such as macOS.",
        }),

      // Activity.
      activityDescription: t({
        id: "account.activity-description",
        message:
          "What you did in Kurra, across every tenant of your organization where you're a member, newest first.",
        comment:
          "Description under the Recent activity heading. A tenant is a team or business unit inside the organization.",
      }),
      activityTableLabel: t({
        id: "account.activity-table-label",
        message: "Your recent activity",
        comment: "Accessible name of the table of your recent activity.",
      }),
      actionFilterLabel: t({
        id: "account.action-filter-label",
        message: "Action",
        comment:
          "Accessible name of the menu that filters activity by action. Action is a noun here: a kind of event, such as a token created.",
      }),
      actionFilterValue: (value: string) =>
        t({
          id: "account.action-filter-value",
          message: `Action: ${{ value }}`,
          comment:
            "Label of the action filter button. The placeholder is the chosen action or All actions.",
        }),
      actionAll: t({
        id: "account.action-all",
        message: "All actions",
        comment: "Filter option that shows every kind of action.",
      }),
      colWhen: t({
        id: "account.col-when",
        message: "Time",
        comment: "Column header: when an event happened.",
      }),
      colAction: t({
        id: "account.col-action",
        message: "Action",
        comment: "Column header: the kind of event, such as a token created.",
      }),
      colResource: t({
        id: "account.col-resource",
        message: "Resource",
        comment: "Column header: the thing an event was about.",
      }),
      colActivityTenant: t({
        id: "account.col-activity-tenant",
        message: "Tenant",
        comment: "Column header: the tenant an event happened in.",
      }),
      loadMore: t({
        id: "account.load-more",
        message: "Load more events",
        comment: "Button that loads the next page of activity events.",
      }),
      activityEmptyForPeriodTitle: t({
        id: "account.activity-empty-title",
        message: "No activity in the last 24 hours",
        comment:
          "Title of the empty state when nothing was recorded for you in the default time range.",
      }),
      activityEmptyForPeriodDescription: t({
        id: "account.activity-empty-description",
        message: "Nothing you did was recorded in the last 24 hours.",
        comment: "Body of the empty state of the activity table.",
      }),
      activityEmptyForPeriodAction: t({
        id: "account.activity-empty-action",
        message: "Show last 30 days",
        comment:
          "Button in the empty activity state that widens the time range to 30 days.",
      }),
      activityNoMatchTitle: t({
        id: "account.activity-no-match-title",
        message: "No activity matches your filters",
        comment:
          "Title of the empty state when the action or time range filters leave no events.",
      }),
      activityErrorTitle: t({
        id: "account.activity-error-title",
        message: "Couldn't load your activity",
        comment: "Title of the error shown when your activity fails to load.",
      }),
      activityLoaded: (n: number) =>
        t({
          id: "account.activity-loaded",
          message: plural(n, {
            one: "# more event loaded",
            other: "# more events loaded",
          }),
          comment:
            "Announced to screen readers after Load more events adds a page of events.",
        }),

      // Activity row detail.
      rowDetailTime: t({
        id: "account.row-detail-time",
        message: "Time",
        comment: "Label in the expanded activity row: when the event happened.",
      }),
      rowDetailAction: t({
        id: "account.row-detail-action",
        message: "Action",
        comment:
          "Label in the expanded activity row: the event's action code, shown as recorded.",
      }),
      rowDetailTenant: t({
        id: "account.row-detail-tenant",
        message: "Tenant",
        comment:
          "Label in the expanded activity row: the tenant the event happened in.",
      }),
      rowDetailResource: t({
        id: "account.row-detail-resource",
        message: "Resource",
        comment:
          "Label in the expanded activity row: the thing the event was about.",
      }),
      rowDetailDetails: t({
        id: "account.row-detail-details",
        message: "Details",
        comment:
          "Label in the expanded activity row: extra detail recorded with the event.",
      }),
      rowDetailRaw: t({
        id: "account.row-detail-raw",
        message: "Raw JSON",
        comment:
          "Label in the expanded activity row above the whole event exactly as the API returns it, shown as formatted JSON with line numbers.",
      }),
      copyResource: t({
        id: "account.copy-resource",
        message: "Copy resource",
        comment:
          "Accessible name of the button that copies the event's resource.",
      }),
    }),
    [t],
  );
}

export type AccountMessages = ReturnType<typeof useAccountMessages>;

/** Copy for the expiry field of the create token dialog. */
export function useLifetimeMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      label: t({
        id: "account.lifetime-label",
        message: "Days until expiry",
        comment:
          "Label of the field where you enter how many days a token lasts.",
      }),
      unit: t({
        id: "account.lifetime-unit",
        message: "days",
        comment: "Unit shown inside the number field for the token lifetime.",
      }),
      helperCapped: (max: number, defaultDays: number) =>
        t({
          id: "account.lifetime-helper-capped",
          message: `Tokens can last up to ${plural(max, { one: "# day", other: "# days" })}, a limit set by your organization or tenant. The default is ${plural(defaultDays, { one: "# day", other: "# days" })}.`,
          comment:
            "Helper text under the token lifetime field. The first number is the longest allowed lifetime, the second is the default.",
        }),
      helperDefault: (defaultDays: number) =>
        t({
          id: "account.lifetime-helper-default",
          message: `The default is ${plural(defaultDays, { one: "# day", other: "# days" })}. Your organization hasn't set a longest lifetime.`,
          comment:
            "Helper text under the token lifetime field when no longest lifetime is set. The number is the default lifetime in days.",
        }),
      never: t({
        id: "account.lifetime-never",
        message: "Never expires",
        comment:
          "Label of a checkbox that makes a token last until it is revoked. Shown only when no longest lifetime is set.",
      }),
      whole: t({
        id: "account.lifetime-whole",
        message: "Enter a whole number of days.",
        comment: "Validation message when the lifetime isn't a whole number.",
      }),
      required: t({
        id: "account.lifetime-required",
        message: "Enter a number of days.",
        comment:
          "Validation message when the lifetime is blank but a default applies.",
      }),
      aboveCeiling: (max: number) =>
        t({
          id: "account.lifetime-above-ceiling",
          message: plural(max, {
            one: "Enter at most # day.",
            other: "Enter at most # days.",
          }),
          comment:
            "Validation message when the lifetime is longer than the limit. The number is the limit.",
        }),
      belowMin: t({
        id: "account.lifetime-below-min",
        message: "Enter at least 1 day.",
        comment: "Validation message when the lifetime is less than 1 day.",
      }),
      serverRejected: t({
        id: "account.lifetime-server-rejected",
        message:
          "Enter a number of days within the limit set by your organization or tenant.",
        comment:
          "Validation message when the server rejects the lifetime, for example because the limit changed.",
      }),
    }),
    [t],
  );
}

export type LifetimeMessages = ReturnType<typeof useLifetimeMessages>;
