import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import { useRolesMessages } from "../roles/roles.messages";
import { SYSTEM_ROLE_ORDER } from "../roles/roles-model";

/** Used for the route key and the title bar, which are not shown as page copy. */
export const MEMBERS_ROUTE_KEY = "access/users";

const isSystemRole = (name: string) =>
  (SYSTEM_ROLE_ORDER as readonly string[]).includes(name);

/** Copy for Access > Members. Every string is a message; nothing is assembled from fragments. */
export function useMembersMessages() {
  const { t } = useLingui();
  const format = useFormat();
  const roles = useRolesMessages();
  return useMemo(() => {
    const roleName = (name: string) =>
      roles.roleName({ name, is_system: isSystemRole(name) });
    return {
      roleName,
      pageTitle: t({
        id: "members.page-title",
        message: "Members",
        comment: "Page heading for the members of a tenant.",
      }),
      documentTitle: t({
        id: "members.document-title",
        message: "Members | kurra",
        comment:
          "Browser tab title. kurra is the product name and stays untranslated.",
      }),
      description: (tenant: string) =>
        t({
          id: "members.description",
          message: `Members are the people with access to ${{ tenant }}. Each has one role, which decides what they can do.`,
          comment:
            "Page description under the Members heading. The placeholder is the tenant name.",
        }),
      scope: (tenant: string) =>
        t({
          id: "members.scope",
          message: `Tenant ${{ tenant }}`,
          comment:
            "Chip naming the tenant an action applies to. The placeholder is the tenant name.",
        }),
      you: t({
        id: "members.you",
        message: "You",
        comment: "Badge on the row of the person who is signed in.",
      }),

      // Gates.
      noPermissionTitle: t({
        id: "members.no-permission.title",
        message: "You need access to view members",
        comment:
          "Heading when the person lacks the permission to read members.",
      }),
      noPermissionDescription: t({
        id: "members.no-permission.description",
        message:
          "Viewing members needs the `users:read` permission in this tenant, which a member with the Admin role can grant.",
        comment:
          "Body of the no-access state. Text between backticks is a permission key shown in code font: keep the backticks and the key unchanged.",
      }),
      needsWrite: t({
        id: "members.needs-write",
        message: "Managing members needs the users:write permission.",
        comment:
          "Reason a members action isn’t available. users:write is a permission key and stays untranslated.",
      }),
      needsRevoke: t({
        id: "members.needs-revoke",
        message: "Revoking sessions needs the sessions:revoke permission.",
        comment:
          "Reason the revoke sessions action isn’t available. sessions:revoke is a permission key and stays untranslated.",
      }),
      selfRemove: t({
        id: "members.self-remove",
        message:
          "You can’t remove yourself. Another member with the Admin role can remove you.",
        comment:
          "Reason Remove member isn’t available on the row of the person who is signed in.",
      }),
      soleAdmin: t({
        id: "members.sole-admin",
        message:
          "A tenant needs at least one member with the Admin role. Give another member the Admin role first.",
        comment:
          "Shown when the only member with the Admin role would be demoted or removed. Admin is a role name.",
      }),

      // Actions.
      addAction: t({
        id: "members.add-action",
        message: "Add member",
        comment: "Button that opens the dialog to add a member to the tenant.",
      }),
      refreshAction: t({
        id: "members.refresh-action",
        message: "Refresh",
        comment: "Button that reloads the member list. Refresh is a verb.",
      }),
      retry: t({
        id: "members.retry",
        message: "Try again",
        comment: "Button that repeats a request that failed.",
      }),
      openDetails: t({
        id: "members.open-details",
        message: "Open details",
        comment: "Menu item that opens the details panel of a member.",
      }),
      copyEmail: t({
        id: "members.copy-email",
        message: "Copy email",
        comment: "Menu item and button that copy a member’s email address.",
      }),
      copiedEmail: t({
        id: "members.copied-email",
        message: "Email copied",
        comment: "Notification after the email address was copied.",
      }),
      copyFailed: t({
        id: "members.copy-failed",
        message: "Couldn’t copy the email. Select it and copy it yourself.",
        comment:
          "Notification when copying the email address to the clipboard failed.",
      }),
      changeRole: t({
        id: "members.change-role",
        message: "Change role",
        comment:
          "Menu item and button that open the dialog to give a member a different role. Change is a verb.",
      }),
      revokeSessions: t({
        id: "members.revoke-sessions",
        message: "Revoke sessions",
        comment:
          "Menu item and button that end every browser session of a member. Revoke is a verb.",
      }),
      removeAction: t({
        id: "members.remove-action",
        message: "Remove member",
        comment:
          "Menu item and button that remove a member from the tenant. Remove is a verb.",
      }),
      copyId: t({
        id: "members.copy-id",
        message: "Copy member ID",
        comment:
          "Accessible name of the button that copies a member’s identifier.",
      }),

      // Toolbar and table.
      filtersLabel: t({
        id: "members.filters-label",
        message: "Filter members",
        comment:
          "Accessible name of the toolbar with the search box and filters. Filter is a verb here.",
      }),
      searchLabel: t({
        id: "members.search-label",
        message: "Search members",
        comment: "Accessible name of the member search box.",
      }),
      searchPlaceholder: t({
        id: "members.search-placeholder",
        message: "Search by email or role",
        comment:
          "Placeholder in the member search box when the search matches email and role.",
      }),
      searchPlaceholderServer: t({
        id: "members.search-placeholder-server",
        message: "Search by email",
        comment:
          "Placeholder in the member search box when the search matches email only.",
      }),
      filterRole: t({
        id: "members.filter-role",
        message: "Role",
        comment: "Name of the filter that narrows the list by role.",
      }),
      filterActivity: t({
        id: "members.filter-activity",
        message: "Last active",
        comment:
          "Name of the filter that narrows the list by how recently a member was active.",
      }),
      activityRecent: t({
        id: "members.activity.recent",
        message: "Active in the last 30 days",
        comment: "Option of the Last active filter.",
      }),
      activityStale: t({
        id: "members.activity.stale",
        message: "Not active for 30 days or more",
        comment: "Option of the Last active filter.",
      }),
      activityNever: t({
        id: "members.activity.never",
        message: "Never active",
        comment: "Option of the Last active filter.",
      }),
      chip: (label: string, value: string) =>
        t({
          id: "members.chip",
          message: `${{ label }}: ${{ value }}`,
          comment:
            "Chip for an applied filter. The first placeholder is the filter name, the second the chosen value, for example Role: Admin.",
        }),
      searchChip: (q: string) =>
        t({
          id: "members.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Chip for an applied search. The placeholder is the text searched for. Search is a noun here.",
        }),
      tableLabel: t({
        id: "members.table-label",
        message: "Members",
        comment: "Accessible name of the table of members.",
      }),
      resultsHeading: t({
        id: "members.results-heading",
        message: "Members",
        comment: "Heading read by screen readers before the table of members.",
      }),
      rowLabel: (email: string, role: string) =>
        t({
          id: "members.row-label",
          message: `${{ email }}, ${{ role }}`,
          comment:
            "Accessible name of a member row. The first placeholder is the email address, the second the role name.",
        }),
      rowLabelNoRole: (email: string) =>
        t({
          id: "members.row-label-no-role",
          message: `${{ email }}, no role`,
          comment:
            "Accessible name of a member row when the member has no role. The placeholder is the email address.",
        }),
      colMember: t({
        id: "members.col-member",
        message: "Member",
        comment: "Table column header: the member’s email address.",
      }),
      colRole: t({
        id: "members.col-role",
        message: "Role",
        comment: "Table column header: the member’s role.",
      }),
      colActive: t({
        id: "members.col-active",
        message: "Last active",
        comment: "Table column header: when the member was last active.",
      }),
      colAdded: t({
        id: "members.col-added",
        message: "Added",
        comment: "Table column header: when the member was added.",
      }),
      colActions: t({
        id: "members.col-actions",
        message: "Actions",
        comment: "Table column header of the row actions menu.",
      }),
      colStatus: t({
        id: "members.col-status",
        message: "Status",
        comment:
          "Table column header: whether the member has signed in or used a token.",
      }),
      colSignIn: t({
        id: "members.col-sign-in",
        message: "Sign-in method",
        comment:
          "Table column header: how the member signs in, for example GitHub.",
      }),
      colSessions: t({
        id: "members.col-sessions",
        message: "Sessions",
        comment:
          "Table column header: how many browser sessions the member has.",
      }),
      colTokens: t({
        id: "members.col-tokens",
        message: "Tokens",
        comment:
          "Table column header: how many tokens are attributed to the member.",
      }),
      neverActive: t({
        id: "members.never-active",
        message: "Never",
        comment:
          "Shown in the Last active column when the member has never been active.",
      }),
      noRole: t({
        id: "members.no-role",
        message: "No role",
        comment: "Shown when a member has no role.",
      }),
      statusActive: t({
        id: "members.status-active",
        message: "Active",
        comment: "Status of a member who has signed in or used a token.",
      }),
      statusPending: t({
        id: "members.status-pending",
        message: "Not signed in yet",
        comment:
          "Status of a member who has neither signed in nor used a token.",
      }),
      providerLabel: (provider: string) => {
        if (provider === "github")
          return t({
            id: "members.provider.github",
            message: "GitHub",
            comment: "Sign-in method. GitHub is a product name.",
          });
        if (provider === "sso")
          return t({
            id: "members.provider.sso",
            message: "Single sign-on",
            comment: "Sign-in method: the organization’s single sign-on.",
          });
        // An unknown provider id from the server, shown as written.
        return provider.charAt(0).toUpperCase() + provider.slice(1);
      },
      noProviders: t({
        id: "members.no-providers",
        message: "None",
        comment: "Shown when a member has no sign-in method linked.",
      }),
      loadMore: t({
        id: "members.load-more",
        message: "Load more members",
        comment: "Button that loads the next page of members.",
      }),
      loadingMore: t({
        id: "members.loading-more",
        message: "Loading more members",
        comment: "Button label while the next page of members loads.",
      }),
      showingOf: (shown: number) =>
        t({
          id: "members.showing-of",
          message: plural(shown, {
            one: "Showing # member. More members are available.",
            other: "Showing # members. More members are available.",
          }),
          comment:
            "Shown under the table when more pages exist. The number is how many members are loaded.",
        }),
      showingOfTotal: (shown: number, total: number) =>
        t({
          id: "members.showing-of-total",
          message: `Showing ${{ shown: format.number(shown) }} of ${plural(total, { one: "# member", other: "# members" })}`,
          comment:
            "Shown under the table when more pages exist. The first placeholder is how many members are loaded, the second how many members match in total, with the noun.",
        }),

      // Member limit.
      seats: (used: number, max: number) =>
        t({
          id: "members.seats",
          message: `${{ used: format.number(used) }} of ${plural(max, { one: "# member", other: "# members" })}`,
          comment:
            "Header chip: members in use out of the number the plan includes. The first placeholder is the members in use, the second the plan’s limit with the noun.",
        }),
      seatsNote: t({
        id: "members.seats-note",
        message: "Pending invites count toward the limit.",
        comment:
          "Tooltip on the member count in the page header. The limit is the number of members the plan includes.",
      }),
      atSeatLimit: (max: number) =>
        t({
          id: "members.at-seat-limit",
          message: plural(max, {
            one: "Your plan includes # member, and that member limit is reached. Remove a member or revoke an invite, or ask an organization owner about your plan.",
            other:
              "Your plan includes # members, and that member limit is reached. Remove a member or revoke an invite, or ask an organization owner about your plan.",
          }),
          comment:
            "Reason Add member isn’t available. The number is the plan’s member limit. A plan is what an organization may use: Free, Team or Enterprise.",
        }),
      truncated: (n: number) =>
        t({
          id: "members.truncated",
          message: plural(n, {
            one: "Search and filters cover only the first # member, so some matches may be missing.",
            other:
              "Search and filters cover only the first # members, so some matches may be missing.",
          }),
          comment:
            "Warning above the table when the list was cut off. The number is how many members were loaded.",
        }),
      resultAnnouncement: (n: number) =>
        t({
          id: "members.result-announcement",
          message: plural(n, {
            0: "No members match",
            one: "# member shown",
            other: "# members shown",
          }),
          comment:
            "Announced to screen readers after the search or filters change. The number is how many members are shown.",
        }),
      loadMoreHint: t({
        id: "members.load-more-hint",
        message:
          "Search and filters cover the members loaded so far. Load more members to include more.",
        comment:
          "Shown under the table when a search or filter is on and more pages exist.",
      }),

      // Empty and error states.
      emptyTitle: t({
        id: "members.empty.title",
        message: "No members yet",
        comment:
          "Heading of the first-use state when the tenant has no members.",
      }),
      emptyDescription: t({
        id: "members.empty.description",
        message:
          "Invite a GitHub username so a person can sign in with a role, or add a member by email. Each member has exactly one role.",
        comment: "Body of the first-use state when the tenant has no members.",
      }),
      noMatchTitle: t({
        id: "members.no-match.title",
        message: "No members match",
        comment: "Heading when the search and filters find no member.",
      }),
      loadFailed: (reason: string) =>
        t({
          id: "members.load-failed",
          message: `Couldn’t load members. ${{ reason }}`,
          comment:
            "Error shown in place of the member table. The placeholder is a sentence saying why and what to do.",
        }),
      notFoundTitle: t({
        id: "members.not-found.title",
        message: "That member isn’t in this tenant",
        comment: "Heading when the member in the address isn’t in this tenant.",
      }),
      notFoundDescription: t({
        id: "members.not-found.description",
        message:
          "The member may have been removed, or the link is for another tenant.",
        comment: "Body of the member-not-found state.",
      }),
      notFoundAction: t({
        id: "members.not-found.action",
        message: "Close",
        comment: "Button that dismisses the member-not-found message.",
      }),

      // Pending invites.
      invitesHeading: t({
        id: "members.invites.heading",
        message: "Pending invites",
        comment:
          "Heading of the section listing invites that haven’t been used.",
      }),
      invitesDescription: t({
        id: "members.invites.description",
        message:
          "An invite lets a GitHub username sign in to this tenant with a role. It’s used when that person first signs in to kurra with GitHub, and it expires after 14 days.",
        comment:
          "Description under the Pending invites heading. kurra is the product name and stays untranslated.",
      }),
      invitesLabel: t({
        id: "members.invites.label",
        message: "Pending invites",
        comment: "Accessible name of the table of pending invites.",
      }),
      colLogin: t({
        id: "members.invites.col-login",
        message: "GitHub username",
        comment: "Table column header: the GitHub username an invite is for.",
      }),
      colInvitedBy: t({
        id: "members.invites.col-invited-by",
        message: "Invited by",
        comment: "Table column header: the member who created the invite.",
      }),
      colExpires: t({
        id: "members.invites.col-expires",
        message: "Expires",
        comment: "Table column header: when the invite expires.",
      }),
      expired: t({
        id: "members.invites.expired",
        message: "Expired",
        comment: "Badge on an invite that has passed its expiry time.",
      }),
      inviterUnknown: t({
        id: "members.invites.inviter-unknown",
        message: "Removed or not loaded",
        comment:
          "Shown in the Invited by column when the person who made the invite isn’t known, because they were removed or aren’t in the loaded list.",
      }),
      revokeInvite: t({
        id: "members.invites.revoke",
        message: "Revoke invite",
        comment:
          "Menu item and button that revoke a pending invite. Revoke is a verb.",
      }),
      revokeInviteTitle: (login: string) =>
        t({
          id: "members.invites.revoke-title",
          message: `Revoke invite for ${{ login }}?`,
          comment:
            "Heading of the confirmation to revoke an invite. The placeholder is the GitHub username.",
        }),
      revokeInviteEffect: (login: string) =>
        t({
          id: "members.invites.revoke-effect",
          message: `${{ login }} can no longer use this invite to join this tenant.`,
          comment:
            "Consequence in the revoke invite confirmation. The placeholder is the GitHub username.",
        }),
      revokeInviteConsequence: t({
        id: "members.invites.revoke-consequence",
        message:
          "You can’t undo this, but you can invite the same GitHub username again.",
        comment: "Consequence in the revoke invite confirmation.",
      }),
      revokedInvite: (login: string) =>
        t({
          id: "members.invites.revoked-toast",
          message: `Invite for ${{ login }} revoked`,
          comment:
            "Notification after an invite is revoked. The placeholder is the GitHub username.",
        }),
      revokeInviteFailed: (login: string, reason: string) =>
        t({
          id: "members.invites.revoke-failed",
          message: `Couldn’t revoke the invite for ${{ login }}. ${{ reason }}`,
          comment:
            "Error in the revoke invite confirmation. The first placeholder is the GitHub username, the second a sentence saying why and what to do.",
        }),
      inviteGone: t({
        id: "members.invites.gone",
        message: "The invite was already used or revoked.",
        comment:
          "Reason the revoke failed because the invite no longer exists.",
      }),
      invitesFailed: (reason: string) =>
        t({
          id: "members.invites.load-failed",
          message: `Couldn’t load pending invites. ${{ reason }}`,
          comment:
            "Error shown in place of the pending invites. The placeholder is a sentence saying why and what to do.",
        }),

      // Drawer.
      drawerDescription: t({
        id: "members.drawer.description",
        message: "Role, activity, sessions, and tokens of this member",
        comment: "Description under the member’s email in the details panel.",
      }),
      factEmail: t({
        id: "members.drawer.fact-email",
        message: "Email",
        comment: "Label of the member’s email address in the details panel.",
      }),
      factName: t({
        id: "members.drawer.fact-name",
        message: "Name",
        comment:
          "Label of the member’s display name and GitHub username in the details panel.",
      }),
      factStatus: t({
        id: "members.drawer.fact-status",
        message: "Status",
        comment: "Label of the member’s status in the details panel.",
      }),
      factRole: t({
        id: "members.drawer.fact-role",
        message: "Role",
        comment: "Label of the member’s role in the details panel.",
      }),
      viewRole: t({
        id: "members.drawer.view-role",
        message: "View role details",
        comment:
          "Link from a member’s role to the Roles page, where the role’s permissions are listed.",
      }),
      roleNotLinked: t({
        id: "members.drawer.role-not-linked",
        message:
          "Role details need the roles:read permission and the Enterprise plan.",
        comment:
          "Shown instead of the role link when the Roles page can’t be opened. roles:read is a permission key and stays untranslated. Enterprise is a plan name.",
      }),
      factActive: t({
        id: "members.drawer.fact-active",
        message: "Last active",
        comment:
          "Label of when the member was last active in the details panel.",
      }),
      activeNote: t({
        id: "members.drawer.active-note",
        message:
          "The later of their latest session and latest token use in this tenant.",
        comment:
          "Explains how Last active is worked out. Their refers to the member.",
      }),
      factLastLogin: t({
        id: "members.drawer.fact-last-sign-in",
        message: "Last sign-in",
        comment: "Label of when the member last signed in.",
      }),
      neverSignedIn: t({
        id: "members.drawer.never-signed-in",
        message: "Never",
        comment: "Shown when the member has never signed in.",
      }),
      factAdded: t({
        id: "members.drawer.fact-added",
        message: "Added",
        comment: "Label of when the member was added.",
      }),
      factId: t({
        id: "members.drawer.fact-id",
        message: "Member ID",
        comment: "Label of the member’s identifier.",
      }),
      sessionsHeading: t({
        id: "members.drawer.sessions-heading",
        message: "Active sessions",
        comment:
          "Label of the member’s signed-in browsers in the details panel.",
      }),
      sessionsNone: t({
        id: "members.drawer.sessions-none",
        message: "No active sessions",
        comment: "Shown when the member has no active browser session.",
      }),
      sessionsLoading: t({
        id: "members.drawer.sessions-loading",
        message: "Loading sessions",
        comment: "Shown while the member’s sessions load.",
      }),
      sessionsError: t({
        id: "members.drawer.sessions-error",
        message: "Couldn’t load sessions. Reopen the member to try again.",
        comment: "Shown when the member’s sessions fail to load.",
      }),
      sessionsUnavailable: t({
        id: "members.drawer.sessions-unavailable",
        message:
          "This kurra deployment doesn’t keep browser sessions, so none are listed.",
        comment:
          "Shown when the server has no session list. kurra is the product name and stays untranslated.",
      }),
      sessionItem: (summary: string) =>
        summary ||
        t({
          id: "members.drawer.session-unknown",
          message: "Unknown browser",
          comment: "Name of a session whose browser couldn’t be identified.",
        }),
      sessionSeen: t({
        id: "members.drawer.session-seen",
        message: "Last seen",
        comment:
          "Label before the time a session was last used. The time follows it.",
      }),
      sessionCurrent: t({
        id: "members.drawer.session-current",
        message: "Current session",
        comment:
          "Badge on the session the person is using right now to view the page.",
      }),
      endSession: t({
        id: "members.drawer.end-session",
        message: "Revoke session",
        comment:
          "Button that revokes one browser session of the member. Revoke is a verb.",
      }),
      endSessionLabel: (summary: string) =>
        t({
          id: "members.drawer.end-session-label",
          message: `Revoke session: ${{ summary }}`,
          comment:
            "Accessible name of the Revoke session button. The placeholder is the browser and system. It must start with the visible label.",
        }),
      endedSession: t({
        id: "members.drawer.ended-session-toast",
        message: "Session revoked",
        comment: "Notification after a session is revoked.",
      }),
      endSessionFailed: (reason: string) =>
        t({
          id: "members.drawer.end-session-failed",
          message: `Couldn’t revoke the session. ${{ reason }}`,
          comment:
            "Error notification. The placeholder is a sentence saying why and what to do.",
        }),
      endSessionGone: t({
        id: "members.drawer.end-session-gone",
        message: "The session had already ended.",
        comment:
          "Reason the revoke failed because the session no longer exists.",
      }),
      tokensHeading: t({
        id: "members.drawer.tokens-heading",
        message: "Attributed tokens",
        comment:
          "Label of the tokens created for or by the member, in the details panel.",
      }),
      tokenCount: (n: number) =>
        t({
          id: "members.drawer.token-count",
          message: plural(n, {
            one: "# active token",
            other: "# active tokens",
          }),
          comment:
            "Number of tokens attributed to the member that haven’t expired or been revoked.",
        }),
      tokenItem: (name: string, role: string) =>
        t({
          id: "members.drawer.token-item",
          message: `${{ name }} (${{ role }})`,
          comment:
            "A token in the member’s list. The first placeholder is the token name, the second the token’s role name.",
        }),
      tokensNone: t({
        id: "members.drawer.tokens-none",
        message: "None",
        comment: "Shown when no token is attributed to the member.",
      }),
      tokensMore: t({
        id: "members.drawer.tokens-more",
        message: "This list shows only some of the tokens.",
        comment: "Shown when the member has more tokens than the list holds.",
      }),
      tokensLoading: t({
        id: "members.drawer.tokens-loading",
        message: "Loading tokens",
        comment: "Shown while the member’s tokens load.",
      }),
      tokensError: t({
        id: "members.drawer.tokens-error",
        message: "Couldn’t load tokens. Reopen the member to try again.",
        comment: "Shown when the member’s tokens fail to load.",
      }),
      tokensNeedRead: t({
        id: "members.drawer.tokens-need-read",
        message: "Viewing tokens needs the tokens:read permission.",
        comment:
          "Shown instead of the token list. tokens:read is a permission key and stays untranslated.",
      }),
      manageTokens: t({
        id: "members.drawer.manage-tokens",
        message: "Manage tokens",
        comment: "Link to the Tokens page.",
      }),

      // Add dialog.
      addTitle: t({
        id: "members.add.title",
        message: "Add member",
        comment: "Heading of the dialog that adds a member.",
      }),
      addDescription: t({
        id: "members.add.description",
        message:
          "Choose how to add the member. Either way, they get one role in this tenant.",
        comment: "Description under the Add member dialog heading.",
      }),
      modeLabel: t({
        id: "members.add.mode-label",
        message: "Add method",
        comment:
          "Accessible name of the switch between inviting a GitHub username and adding by email.",
      }),
      modeGithub: t({
        id: "members.add.mode-github",
        message: "Invite GitHub username",
        comment: "Option that invites a person by GitHub username.",
      }),
      modeEmail: t({
        id: "members.add.mode-email",
        message: "Add by email",
        comment: "Option that adds a member by email address.",
      }),
      githubLabel: t({
        id: "members.add.github-label",
        message: "GitHub username",
        comment: "Label of the field for the GitHub username to invite.",
      }),
      githubHelp: t({
        id: "members.add.github-help",
        message:
          "Lets this GitHub username join this tenant with the role you choose. The invite is used at their first sign-in and expires after 14 days.",
        comment: "Help text under the GitHub username field.",
      }),
      emailLabel: t({
        id: "members.add.email-label",
        message: "Email",
        comment: "Label of the field for the email address of the new member.",
      }),
      emailHelp: t({
        id: "members.add.email-help",
        message:
          "Creates the member now and sends no message. It doesn’t invite them to sign in.",
        comment:
          "Help text under the email field. It states that adding by email sends nothing and gives no way to sign in.",
      }),
      roleLabel: t({
        id: "members.add.role-label",
        message: "Role",
        comment: "Label of the role field.",
      }),
      systemGroup: t({
        id: "members.add.system-group",
        message: "System roles",
        comment: "Heading of the group of built-in roles in the role list.",
      }),
      customGroup: t({
        id: "members.add.custom-group",
        message: "Custom roles",
        comment: "Heading of the group of roles the tenant created.",
      }),
      customTag: t({
        id: "members.add.custom-tag",
        message: "Custom",
        comment: "Badge on a role the tenant created.",
      }),
      roleHelp: t({
        id: "members.add.role-help",
        message:
          "Starts as Read only, the role with the least access. You can change it later.",
        comment: "Help text under the role field. Read only is a role name.",
      }),
      githubRequired: t({
        id: "members.add.github-required",
        message: "Enter a GitHub username.",
        comment: "Error under the GitHub username field when it is empty.",
      }),
      githubInvalid: t({
        id: "members.add.github-invalid",
        message:
          "Use only letters, numbers, and single hyphens, up to 39 characters.",
        comment: "Error under the GitHub username field when it isn’t valid.",
      }),
      emailRequired: t({
        id: "members.add.email-required",
        message: "Enter an email address.",
        comment: "Error under the email field when it is empty.",
      }),
      emailInvalid: t({
        id: "members.add.email-invalid",
        message: "Enter an email address like name@example.com.",
        comment: "Error under the email field when it isn’t a valid address.",
      }),
      emailTooLong: (max: number) =>
        t({
          id: "members.add.email-too-long",
          message: `Enter an email address of ${{ max: format.number(max) }} characters or fewer.`,
          comment: "Error under the email field. The placeholder is the limit.",
        }),
      alreadyMember: t({
        id: "members.add.already-member",
        message:
          "This email address already belongs to a member of this tenant.",
        comment: "Error under the email field when the member exists.",
      }),
      alreadyInvited: t({
        id: "members.add.already-invited",
        message: "This GitHub username already has a pending invite.",
        comment: "Error under the GitHub username field when an invite exists.",
      }),
      addSubmitGithub: t({
        id: "members.add.submit-github",
        message: "Create invite",
        comment:
          "Button that creates an invite for a GitHub username. kurra sends no message.",
      }),
      addSubmitEmail: t({
        id: "members.add.submit-email",
        message: "Add member",
        comment: "Button that adds a member by email address.",
      }),
      invited: (login: string) =>
        t({
          id: "members.add.invited-toast",
          message: `Invite created for ${{ login }}`,
          comment:
            "Notification after an invite is created. The placeholder is the GitHub username.",
        }),
      addedMember: (email: string) =>
        t({
          id: "members.add.added-toast",
          message: `Added ${{ email }} as a member`,
          comment:
            "Notification after a member is added. The placeholder is the email address.",
        }),
      addFailed: (reason: string) =>
        t({
          id: "members.add.failed",
          message: `Couldn’t add the member. ${{ reason }}`,
          comment:
            "Error in the Add member dialog. The placeholder is a sentence saying why and what to do.",
        }),
      quotaExceeded: t({
        id: "members.add.quota-exceeded",
        message:
          "Your plan’s member limit is reached. Remove a member or revoke an invite, or ask an organization owner about your plan.",
        comment:
          "Error in the Add member dialog when the plan’s member limit is used up. Pending invites count toward the limit.",
      }),
      addForbidden: t({
        id: "members.add.forbidden",
        message: "Adding members needs the users:write permission.",
        comment:
          "Error in the Add member dialog. users:write is a permission key and stays untranslated.",
      }),
      roleNotSet: (email: string) =>
        t({
          id: "members.add.role-not-set",
          message: `Added ${{ email }} with the Read only role, but kurra couldn’t set the role you chose. Change the role in their details.`,
          comment:
            "Notification when the member was added but the chosen role wasn’t applied. The placeholder is the email address. Read only is a role name.",
        }),
      roleInvalid: t({
        id: "members.add.role-invalid",
        message: "That role isn’t available in this tenant.",
        comment: "Error under the role field when the role doesn’t exist.",
      }),
      roleBeyondYou: t({
        id: "members.add.role-beyond-you",
        message: "That role has permissions you don’t have.",
        comment:
          "Error under the role field when the role grants permissions the person choosing lacks.",
      }),
      escalationGrant: (n: number) =>
        t({
          id: "members.escalation-grant",
          message: plural(n, {
            0: "You can’t grant a role with permissions you don’t have. Choose a different role, or ask someone who has them.",
            one: "You can’t grant a role with a permission you don’t have. Choose a different role, or ask someone who has this permission:",
            other:
              "You can’t grant a role with permissions you don’t have. Choose a different role, or ask someone who has these permissions:",
          }),
          comment:
            "Error when a role can’t be given because it grants permissions the person lacks. A list of permission keys follows it after a colon. The number is how many keys are listed.",
        }),
      escalationModify: (n: number) =>
        t({
          id: "members.escalation-modify",
          message: plural(n, {
            0: "You can’t change or remove a member whose role has permissions you don’t have. Ask someone who has them to make this change.",
            one: "You can’t change or remove a member whose role has a permission you don’t have. Ask someone who has this permission to make this change:",
            other:
              "You can’t change or remove a member whose role has permissions you don’t have. Ask someone who has these permissions to make this change:",
          }),
          comment:
            "Error when a member can’t be changed or removed because their role has permissions the person lacks. A list of permission keys follows it after a colon. The number is how many keys are listed.",
        }),

      // Change role dialog.
      changeRoleTitle: (email: string) =>
        t({
          id: "members.change-role.title",
          message: `Change role for ${{ email }}`,
          comment:
            "Heading of the dialog that gives a member a different role. The placeholder is the member’s email address.",
        }),
      changeRoleDescription: t({
        id: "members.change-role.description",
        message: "Each member has exactly one role.",
        comment: "Description under the Change role dialog heading.",
      }),
      changeRoleSubmit: t({
        id: "members.change-role.submit",
        message: "Change role",
        comment: "Button that saves the member’s new role. Change is a verb.",
      }),
      changedRole: (email: string, role: string) =>
        t({
          id: "members.change-role.toast",
          message: `Changed the role of ${{ email }} to ${{ role }}`,
          comment:
            "Notification after a role changes. The first placeholder is the member’s email address, the second the new role name.",
        }),
      roleUnchanged: t({
        id: "members.change-role.unchanged",
        message: "Choose a different role.",
        comment: "Error under the role field when the role wasn’t changed.",
      }),
      changeRoleFailed: (reason: string) =>
        t({
          id: "members.change-role.failed",
          message: `Couldn’t change the role. ${{ reason }}`,
          comment:
            "Error in the Change role dialog. The placeholder is a sentence saying why and what to do.",
        }),
      changeRoleGone: t({
        id: "members.change-role.gone",
        message: "This person is no longer a member of this tenant.",
        comment:
          "Reason the role change failed because the member was removed.",
      }),
      selfRoleWarning: t({
        id: "members.change-role.self-warning",
        message:
          "This is your own account. If the new role has fewer permissions, you may lose access to this page.",
        comment: "Warning when a person changes their own role.",
      }),
      sessionsAdvice: t({
        id: "members.change-role.sessions-advice",
        message:
          "Sessions that are already open may keep the old role until they end. Revoke their sessions to end them now.",
        comment:
          "Note in the Change role dialog for a server that doesn’t apply the role to open sessions.",
      }),
      roleChangeEffect: t({
        id: "members.change-role.effect",
        message:
          "The new role applies to their open sessions on their next request. Tokens attributed to them in this tenant that have permissions the new role lacks are revoked.",
        comment:
          "Note in the Change role dialog saying what happens to sessions and tokens.",
      }),
      currentRole: (role: string) =>
        t({
          id: "members.change-role.current",
          message: `Current role: ${{ role }}`,
          comment:
            "Help text under the role field. The placeholder is the member’s current role name.",
        }),
      currentRoleNone: t({
        id: "members.change-role.current-none",
        message: "Current role: none",
        comment: "Help text under the role field when the member has no role.",
      }),

      // Revoke sessions.
      revokeSessionsTitle: (email: string) =>
        t({
          id: "members.revoke-sessions.title",
          message: `Revoke sessions for ${{ email }}?`,
          comment:
            "Heading of the confirmation to revoke every session of a member. The placeholder is the member’s email address.",
        }),
      revokeSessionsEffect: t({
        id: "members.revoke-sessions.effect",
        message:
          "Every browser session this member has in this tenant ends now. They can sign in again while they remain a member.",
        comment: "Consequence in the revoke sessions confirmation.",
      }),
      revokeSessionsConsequence: t({
        id: "members.revoke-sessions.consequence",
        message: "Their tokens keep working. You can’t undo this.",
        comment:
          "Consequence in the revoke sessions confirmation. Tokens are separate from sessions.",
      }),
      revokeSessionsConfirm: t({
        id: "members.revoke-sessions.confirm",
        message: "Revoke sessions",
        comment: "Button that confirms revoking the member’s sessions.",
      }),
      revokedSessions: (email: string) =>
        t({
          id: "members.revoke-sessions.toast",
          message: `Sessions revoked for ${{ email }}`,
          comment:
            "Notification after sessions are revoked. The placeholder is the member’s email address.",
        }),
      revokeSessionsFailed: (reason: string) =>
        t({
          id: "members.revoke-sessions.failed",
          message: `Couldn’t revoke the sessions. ${{ reason }}`,
          comment:
            "Error in the revoke sessions confirmation. The placeholder is a sentence saying why and what to do.",
        }),
      revokeSessionsUnavailable: t({
        id: "members.revoke-sessions.unavailable",
        message:
          "Revoking sessions isn’t available here, because this kurra deployment keeps no browser sessions.",
        comment:
          "Reason the revoke failed on a server with no session list. kurra is the product name and stays untranslated.",
      }),
      revokeSessionsSelf: t({
        id: "members.revoke-sessions.self",
        message: "This is your own account, so your current session ends too.",
        comment:
          "Consequence shown when the person revokes the sessions of their own account.",
      }),

      // Remove.
      removeTitle: (email: string) =>
        t({
          id: "members.remove.title",
          message: `Remove ${{ email }}?`,
          comment:
            "Heading of the confirmation to remove a member. The placeholder is the member’s email address.",
        }),
      removeDeleteAccount: t({
        id: "members.remove.delete-account",
        message:
          "If this is their only tenant, kurra deletes their account. If they belong to other tenants in the organization, that access stays.",
        comment:
          "Consequence in the remove member confirmation. kurra is the product name and stays untranslated. A tenant is a team or business unit.",
      }),
      removeNoRevoke: t({
        id: "members.remove.no-revoke",
        message:
          "Removal doesn’t end their browser sessions or revoke their tokens. Revoke their sessions first, and revoke their tokens on the Tokens page.",
        comment:
          "Consequence in the remove member confirmation on a server that doesn’t end sessions and tokens itself.",
      }),
      removeRevokes: t({
        id: "members.remove.revokes",
        message:
          "kurra revokes their browser sessions and the tokens attributed to them in this tenant. Nothing in another tenant changes.",
        comment:
          "Consequence in the remove member confirmation. kurra is the product name and stays untranslated.",
      }),
      removeUndo: t({
        id: "members.remove.undo",
        message: "You can’t undo this, but you can add them as a member again.",
        comment: "Consequence in the remove member confirmation.",
      }),
      removeAlsoRevoke: t({
        id: "members.remove.also-revoke",
        message: "Revoke their sessions first",
        comment:
          "Checkbox in the remove member confirmation. When selected, kurra revokes the member’s sessions before removing them.",
      }),
      removeConfirm: t({
        id: "members.remove.confirm",
        message: "Remove member",
        comment: "Button that confirms removing the member.",
      }),
      removed: (email: string) =>
        t({
          id: "members.remove.toast",
          message: `Removed ${{ email }}`,
          comment:
            "Notification after a member is removed. The placeholder is the member’s email address.",
        }),
      removeFailed: (reason: string) =>
        t({
          id: "members.remove.failed",
          message: `Couldn’t remove the member. ${{ reason }}`,
          comment:
            "Error in the remove member confirmation. The placeholder is a sentence saying why and what to do.",
        }),
      removeGone: t({
        id: "members.remove.gone",
        message: "This person is no longer a member of this tenant.",
        comment:
          "Reason the removal failed because the member is already gone.",
      }),

      recordedInAudit: t({
        id: "members.recorded-in-audit",
        message: "Recorded in the audit log.",
        comment:
          "Consequence line in confirmations: the action is written to the audit log.",
      }),
    };
  }, [t, format, roles]);
}

export type MembersMessages = ReturnType<typeof useMembersMessages>;
