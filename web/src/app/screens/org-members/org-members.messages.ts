import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import type { OrgRole } from "../../lib/types-org-members";

/** Used for the route key and the title bar, which are not shown as page copy. */
export const ORG_MEMBERS_ROUTE_KEY = "organization/members";

/** Copy for Organization > Organization members. Every string is a message; nothing is assembled from fragments. */
export function useOrgMembersMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const roleNames: Record<OrgRole, string> = {
      owner: t({
        id: "org-members.role-owner",
        message: "Owner",
        comment:
          "Name of the organization role that manages the whole organization.",
      }),
      auditor: t({
        id: "org-members.role-auditor",
        message: "Auditor",
        comment:
          "Name of the organization role that reads everything, including activity, and changes nothing.",
      }),
      viewer: t({
        id: "org-members.role-viewer",
        message: "Viewer",
        comment:
          "Name of the organization role that reads the organization's settings, tenants and plan.",
      }),
    };
    const roleName = (role: OrgRole) => roleNames[role];
    return {
      roleName,
      roleDescriptions: {
        owner: t({
          id: "org-members.role-owner-description",
          message:
            "Manages the organization: settings, tenants, organization roles, single sign-on and network access.",
          comment: "Explains the Owner organization role, under its name.",
        }),
        auditor: t({
          id: "org-members.role-auditor-description",
          message:
            "Reads everything an owner manages, including organization activity. Changes nothing.",
          comment: "Explains the Auditor organization role, under its name.",
        }),
        viewer: t({
          id: "org-members.role-viewer-description",
          message:
            "Reads the organization's settings, tenants and plan. Can't see organization roles or activity.",
          comment: "Explains the Viewer organization role, under its name.",
        }),
      } satisfies Record<OrgRole, string>,

      pageTitle: t({
        id: "org-members.page-title",
        message: "Organization members",
        comment:
          "Page heading. The page lists who holds an organization role (owner, auditor or viewer).",
      }),
      documentTitle: t({
        id: "org-members.document-title",
        message: "Organization members | Kurra",
        comment:
          "Browser tab title. Kurra is the product name and stays untranslated.",
      }),
      scope: (organization: string) =>
        t({
          id: "org-members.scope",
          message: `Organization ${organization}`,
          comment:
            "Chip naming the organization an action applies to. The placeholder is the organization name.",
        }),
      you: t({
        id: "org-members.you",
        message: "You",
        comment: "Badge on the row of the person who is signed in.",
      }),

      // Gates.
      noPermissionTitle: t({
        id: "org-members.no-permission-title",
        message: "You need access to view organization members",
        comment:
          "Heading shown to someone who can't see who holds organization roles.",
      }),
      noPermissionDescription: t({
        id: "org-members.no-permission-description",
        message:
          "Organization access comes from an organization role. Viewing members needs the owner or auditor role, which an organization owner grants.",
        comment:
          "Body of the no-access state, at most 140 characters. An organization role (owner, auditor or viewer) is separate from the role in a tenant. Owner and auditor are organization role names.",
      }),
      needsWrite: t({
        id: "org-members.needs-write",
        message:
          "Needs the org_memberships:write permission, which only owners have.",
        comment:
          "Reason an action isn't available, shown in a tooltip (at most 80 characters). org_memberships:write is a permission key and stays untranslated. Owners hold the owner organization role.",
      }),
      lastOwnerShort: t({
        id: "org-members.last-owner-short",
        message: "The only owner can't be changed or removed.",
        comment:
          "Tooltip on Change role and Remove role for the organization's only owner.",
      }),
      grantNeedsPeople: t({
        id: "org-members.grant-needs-people",
        message: "Granting a role needs the list of people, which didn't load.",
        comment:
          "Tooltip on Grant role when the list of the organization's people failed to load.",
      }),
      lastOwner: (email: string) =>
        t({
          id: "org-members.last-owner",
          message: `${email} is the only owner of this organization. Make someone else an owner first.`,
          comment:
            "Why the only owner's role can't be changed or removed. The placeholder is an email address or a user id.",
        }),
      lastOwnerServer: t({
        id: "org-members.last-owner-server",
        message:
          "The organization would be left without an owner. Make someone else an owner first, then try again.",
        comment:
          "Shown when the server refuses to demote or remove the last owner of the organization.",
      }),
      noCandidates: t({
        id: "org-members.no-candidates",
        message: "Everyone with an account already has an organization role.",
        comment:
          "Reason the Grant role action isn't available: there is nobody left to grant a role to.",
      }),
      planLocked: t({
        id: "org-members.plan-locked",
        message:
          "The auditor and viewer roles require the Enterprise plan. Owner is available on every plan.",
        comment:
          "Shown under the role choice when the organization's plan lacks the advanced RBAC feature. Auditor, viewer and owner are organization role names.",
      }),
      planLockedShort: t({
        id: "org-members.plan-locked-short",
        message: "Requires the Enterprise plan.",
        comment:
          "Tooltip on an organization role option the plan doesn't include.",
      }),
      peopleUnavailable: t({
        id: "org-members.people-unavailable",
        message:
          "Names couldn't be loaded, so people are shown by user id. Granting a role needs the list of people.",
        comment:
          "Warning when the list of the organization's people failed to load.",
      }),

      // List.
      tableLabel: t({
        id: "org-members.table-label",
        message: "Organization members",
        comment: "Accessible name of the table of organization roles.",
      }),
      resultsHeading: t({
        id: "org-members.results-heading",
        message: "People with an organization role",
        comment: "Heading for screen readers above the table.",
      }),
      colMember: t({
        id: "org-members.col-member",
        message: "Member",
        comment: "Column header: the person (email address).",
      }),
      colRole: t({
        id: "org-members.col-role",
        message: "Organization role",
        comment: "Column header: the person's organization role.",
      }),
      colTenants: t({
        id: "org-members.col-tenants",
        message: "Tenants",
        comment: "Column header: the tenants where the person has an account.",
      }),
      colGranted: t({
        id: "org-members.col-granted",
        message: "Granted",
        comment: "Column header: when the organization role was granted.",
      }),
      colActions: t({
        id: "org-members.col-actions",
        message: "Actions",
        comment: "Column header of the row actions menu. Hidden visually.",
      }),
      noTenants: t({
        id: "org-members.no-tenants",
        message: "None",
        comment: "Shown when the person has no account in any tenant.",
      }),
      tenantList: (names: readonly string[]) => format.list(names),
      rowLabel: (who: string, role: string) =>
        t({
          id: "org-members.row-label",
          message: `${who}, ${role}`,
          comment:
            "Accessible name of a table row. The placeholders are an email address and an organization role name.",
        }),
      emptyTitle: t({
        id: "org-members.empty-title",
        message: "No organization roles yet",
        comment: "Heading when nobody holds an organization role.",
      }),
      emptyDescription: t({
        id: "org-members.empty-description",
        message:
          "An organization role gives a person access to the organization's settings, tenants and activity.",
        comment: "Body of the empty state.",
      }),
      filtersLabel: t({
        id: "org-members.filters-label",
        message: "Filter organization members",
        comment:
          "Accessible name of the toolbar that narrows the list. Filter is a verb here.",
      }),
      searchLabel: t({
        id: "org-members.search-label",
        message: "Search organization members",
        comment: "Accessible name of the search field above the list.",
      }),
      searchPlaceholder: t({
        id: "org-members.search-placeholder",
        message: "Search email, role or tenant",
        comment:
          "Placeholder of the search field above the list of organization members.",
      }),
      searchChip: (q: string) =>
        t({
          id: "org-members.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Applied filter chip for the search text. The placeholder is what was typed.",
        }),
      noMatchTitle: t({
        id: "org-members.no-match-title",
        message: "No matching members",
        comment: "Title when the search matches nobody.",
      }),
      loadFailed: (reason: string) =>
        t({
          id: "org-members.load-failed",
          message: `Couldn't load organization members. ${reason}`,
          comment:
            "Error when the list failed to load. The placeholder is a sentence with the reason.",
        }),

      // Actions.
      grantAction: t({
        id: "org-members.grant-action",
        message: "Grant role",
        comment:
          "Button that opens the dialog to give a person an organization role.",
      }),
      changeRole: t({
        id: "org-members.change-role",
        message: "Change role",
        comment: "Row menu item that changes the person's organization role.",
      }),
      removeAction: t({
        id: "org-members.remove-action",
        message: "Remove role",
        comment:
          "Row menu item that takes away the person's organization role. Their tenant access is not affected.",
      }),

      // Grant dialog.
      grantTitle: t({
        id: "org-members.grant-title",
        message: "Grant organization role",
        comment:
          "Title of the dialog that gives a person an organization role.",
      }),
      grantDescription: t({
        id: "org-members.grant-description",
        message:
          "Choose a person who has an account in this organization and the role they get. Their roles in tenants don't change.",
        comment: "Description in the grant role dialog.",
      }),
      grantSubmit: t({
        id: "org-members.grant-submit",
        message: "Grant role",
        comment: "Submit button of the grant role dialog.",
      }),
      personLabel: t({
        id: "org-members.person-label",
        message: "Person",
        comment: "Label of the field that picks a person by email address.",
      }),
      loadingPeople: t({
        id: "org-members.loading-people",
        message: "Loading people",
        comment:
          "Shown in the grant role dialog while the organization's people load.",
      }),
      personHelp: t({
        id: "org-members.person-help",
        message:
          "Only people with an account in a tenant and no organization role are listed.",
        comment: "Help under the person picker.",
      }),
      personRequired: t({
        id: "org-members.person-required",
        message: "Choose a person.",
        comment: "Error when no person was picked.",
      }),
      personNotInOrg: t({
        id: "org-members.person-not-in-org",
        message: "This person doesn't have an account in this organization.",
        comment:
          "Error when the server says the person is not in the organization.",
      }),
      roleLabel: t({
        id: "org-members.role-label",
        message: "Role",
        comment: "Label of the organization role choice.",
      }),
      roleRequired: t({
        id: "org-members.role-required",
        message: "Choose a role.",
        comment: "Error when no role was chosen.",
      }),
      roleUnchanged: t({
        id: "org-members.role-unchanged",
        message: "Choose a different role.",
        comment:
          "Error when the chosen role is the one the person already has.",
      }),
      roleNotLicensed: t({
        id: "org-members.role-not-licensed",
        message:
          "This role requires the Enterprise plan. Choose Owner, or upgrade the plan.",
        comment:
          "Error when the server refuses an organization role the plan doesn't include. Owner is a role name.",
      }),
      granted: (email: string, role: string) =>
        t({
          id: "org-members.granted",
          message: `Granted the ${role} role to ${email}`,
          comment:
            "Confirmation after granting. The placeholders are an organization role name and an email address.",
        }),
      grantFailed: (reason: string) =>
        t({
          id: "org-members.grant-failed",
          message: `Couldn't grant the role. ${reason}`,
          comment:
            "Error in the grant dialog. The placeholder is a sentence with the reason.",
        }),
      grantForbidden: t({
        id: "org-members.grant-forbidden",
        message:
          "Your organization role can't manage organization roles. An organization owner can.",
        comment:
          "Error when the server refuses to grant because the caller isn't an owner.",
      }),

      // Change dialog.
      changeTitle: (who: string) =>
        t({
          id: "org-members.change-title",
          message: `Change organization role for ${who}`,
          comment:
            "Title of the change role dialog. The placeholder is an email address or a user id.",
        }),
      changeDescription: t({
        id: "org-members.change-description",
        message:
          "The new role applies at once. The person's roles in tenants don't change.",
        comment: "Description in the change role dialog.",
      }),
      changeSubmit: t({
        id: "org-members.change-submit",
        message: "Change role",
        comment: "Submit button of the change role dialog.",
      }),
      currentRole: (role: string) =>
        t({
          id: "org-members.current-role",
          message: `Current role: ${role}.`,
          comment:
            "Help in the change role dialog. The placeholder is an organization role name.",
        }),
      selfDemote: t({
        id: "org-members.self-demote",
        message:
          "This is your own role. If you choose another role, you can't manage organization roles any more.",
        comment: "Warning when an owner changes their own organization role.",
      }),
      changed: (who: string, role: string) =>
        t({
          id: "org-members.changed",
          message: `Changed the organization role of ${who} to ${role}`,
          comment:
            "Confirmation after a role change. The placeholders are an email address and an organization role name.",
        }),
      changeFailed: (reason: string) =>
        t({
          id: "org-members.change-failed",
          message: `Couldn't change the role. ${reason}`,
          comment:
            "Error in the change role dialog. The placeholder is a sentence with the reason.",
        }),
      changeGone: t({
        id: "org-members.change-gone",
        message: "That person no longer has an organization role.",
        comment:
          "Shown when the person being changed has no membership any more.",
      }),
      notFoundTitle: t({
        id: "org-members.not-found-title",
        message: "That person has no organization role",
        comment: "Warning when a link names someone without a membership.",
      }),
      notFoundDescription: t({
        id: "org-members.not-found-description",
        message:
          "Their role may have been removed. Grant them a role to give them organization access again.",
        comment:
          "Body of the warning when a link names someone without a membership.",
      }),
      notFoundAction: t({
        id: "org-members.not-found-action",
        message: "Close",
        comment: "Dismisses the not found warning.",
      }),

      // Remove dialog.
      removeTitle: (who: string) =>
        t({
          id: "org-members.remove-title",
          message: `Remove organization role from ${who}?`,
          comment:
            "Title of the remove confirmation. The placeholder is an email address or a user id.",
        }),
      removeEffect: (who: string, role: string) =>
        t({
          id: "org-members.remove-effect",
          message: `${who} loses the ${role} organization role right away.`,
          comment:
            "What removal does. The placeholders are an email address and an organization role name.",
        }),
      removeTenantsKept: t({
        id: "org-members.remove-tenants-kept",
        message: "Their account and their roles in tenants stay as they are.",
        comment: "Consequence in the remove confirmation.",
      }),
      removeSelf: t({
        id: "org-members.remove-self",
        message:
          "This is your own role. You lose organization access when it's removed.",
        comment: "Consequence when removing your own organization role.",
      }),
      removeUndo: t({
        id: "org-members.remove-undo",
        message: "An owner can grant the role again later.",
        comment: "Consequence in the remove confirmation: how to undo.",
      }),
      recordedInAudit: t({
        id: "org-members.recorded-in-audit",
        message: "Recorded in the audit log.",
        comment: "Last consequence in a confirmation.",
      }),
      removeConfirm: t({
        id: "org-members.remove-confirm",
        message: "Remove role",
        comment: "Confirm button of the remove dialog.",
      }),
      removed: (who: string) =>
        t({
          id: "org-members.removed",
          message: `Removed the organization role of ${who}`,
          comment:
            "Confirmation after removal. The placeholder is an email address or a user id.",
        }),
      removeFailed: (reason: string) =>
        t({
          id: "org-members.remove-failed",
          message: `Couldn't remove the role. ${reason}`,
          comment:
            "Error in the remove dialog. The placeholder is a sentence with the reason.",
        }),
      removeGone: t({
        id: "org-members.remove-gone",
        message: "That organization role was already removed.",
        comment: "Shown when the membership no longer exists.",
      }),

      // Role reference.
      rolesHeading: t({
        id: "org-members.roles-heading",
        message: "Organization roles",
        comment:
          "Heading of the section that explains what each organization role (owner, auditor, viewer) can do.",
      }),
      rolesNote: t({
        id: "org-members.roles-note",
        message:
          "Organization roles are built in and can't be changed. Single sign-on can give them from the server's config file.",
        comment:
          "Note under the Organization roles heading. The config file is the server's configuration file, set by whoever runs Kurra.",
      }),
      rolesLoadFailed: (reason: string) =>
        t({
          id: "org-members.roles-load-failed",
          message: `Couldn't load the organization roles. ${reason}`,
          comment:
            "Error in the Organization roles section. The placeholder is a sentence with the reason.",
        }),
      rolesRetry: t({
        id: "org-members.roles-retry",
        message: "Try again",
        comment: "Button that reloads the organization roles after an error.",
      }),
      showPermissions: (role: string, n: number) =>
        t({
          id: "org-members.roles-show-permissions",
          message: `Show the ${plural(n, { one: "# permission", other: "# permissions" })} of ${role}`,
          comment:
            "Button that reveals the permissions of one organization role. The number is how many; the placeholder is the role name, such as Owner.",
        }),
      hidePermissions: (role: string) =>
        t({
          id: "org-members.roles-hide-permissions",
          message: `Hide the permissions of ${role}`,
          comment:
            "Button that collapses the permissions of one organization role. The placeholder is the role name, such as Owner.",
        }),
      permissionsLabel: (role: string) =>
        t({
          id: "org-members.roles-permissions-label",
          message: `Permissions of ${role}`,
          comment:
            "Accessible name of the list of one organization role's permissions. The placeholder is the role name.",
        }),
      rolesPermissionUnknown: t({
        id: "org-members.roles-permission-unknown",
        message: "No description available.",
        comment:
          "Shown beside a permission key the permission catalog doesn't describe, or while the catalog is unavailable.",
      }),
    };
  }, [t, format]);
}

export type OrgMembersMessages = ReturnType<typeof useOrgMembersMessages>;
