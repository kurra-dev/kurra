import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

/** Used for the route key and the title bar, which are not shown as page copy. */
export const ROLES_ROUTE_KEY = "access/roles";

/** The five system roles, by the name the API returns. */
const SYSTEM_ROLE_NAMES = [
  "admin",
  "security_manager",
  "member",
  "read_only",
  "auditor",
] as const;
type SystemRoleName = (typeof SYSTEM_ROLE_NAMES)[number];
const isSystemRoleName = (name: string): name is SystemRoleName =>
  (SYSTEM_ROLE_NAMES as readonly string[]).includes(name);

/** Copy for Access > Roles. Every string is a message; nothing is assembled from fragments. */
export function useRolesMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(() => {
    const roleNames: Record<SystemRoleName, string> = {
      admin: t({
        id: "roles.system-role.admin",
        message: "Admin",
        comment: "Name of the Admin system role.",
      }),
      security_manager: t({
        id: "roles.system-role.security-manager",
        message: "Security manager",
        comment: "Name of the Security manager system role.",
      }),
      member: t({
        id: "roles.system-role.member",
        message: "Member",
        comment:
          "Name of the Member system role: the role for everyday use of a tenant.",
      }),
      read_only: t({
        id: "roles.system-role.read-only",
        message: "Read only",
        comment: "Name of the Read only system role.",
      }),
      auditor: t({
        id: "roles.system-role.auditor",
        message: "Auditor",
        comment: "Name of the Auditor system role.",
      }),
    };
    const blurbs: Record<SystemRoleName, string> = {
      admin: t({
        id: "roles.system-blurb.admin",
        message: "Every permission in the tenant.",
        comment: "One-line summary of the Admin system role.",
      }),
      security_manager: t({
        id: "roles.system-blurb.security-manager",
        message: "Sets manual decisions and license policy, and retries SBOMs.",
        comment:
          "One-line summary of the Security manager system role. SBOM means software bill of materials.",
      }),
      member: t({
        id: "roles.system-blurb.member",
        message: "Everyday use of the tenant, and can create their own token.",
        comment: "One-line summary of the Member system role.",
      }),
      read_only: t({
        id: "roles.system-blurb.read-only",
        message: "Can view most of the tenant and can’t change anything.",
        comment: "One-line summary of the Read only system role.",
      }),
      auditor: t({
        id: "roles.system-blurb.auditor",
        message: "Can view governance, license policy and activity.",
        comment: "One-line summary of the Auditor system role.",
      }),
    };

    return {
      pageTitle: t({
        id: "roles.page-title",
        message: "Roles",
        comment: "Page heading and navigation name for the roles page.",
      }),
      documentTitle: (page: string) =>
        t({
          id: "roles.document-title",
          message: `${{ page }} | kurra`,
          comment:
            "Browser tab title. The first placeholder is the page heading. kurra is the product name and stays untranslated.",
        }),
      description: (tenant: string) =>
        t({
          id: "roles.description",
          message: `Each member and token in ${{ tenant }} has exactly one role. System roles are fixed, and you can create your own custom roles.`,
          comment:
            "Page description under the Roles heading. The placeholder is the tenant name.",
        }),

      // Header actions.
      createRole: t({
        id: "roles.create-role",
        message: "Create role",
        comment: "Button that opens the form to create a custom role.",
      }),
      createNoWrite: t({
        id: "roles.create-no-write",
        message: "Creating a role needs the roles:write permission.",
        comment:
          "Reason the Create role button isn’t available. roles:write is a permission key and stays untranslated.",
      }),

      // Gates and page states.
      noPermissionTitle: t({
        id: "roles.no-permission.title",
        message: "You need access to view roles",
        comment: "Heading when the person lacks the permission to read roles.",
      }),
      noPermissionDescription: t({
        id: "roles.no-permission.description",
        message:
          "Viewing roles needs the `roles:read` permission in this tenant.",
        comment:
          "Body of the no-access state. Text between backticks is a permission key shown in code font: keep the backticks and the key unchanged.",
      }),
      noPermissionAction: t({
        id: "roles.no-permission.action",
        message: "Request access",
        comment:
          "Label of a button that isn’t available. The reason beside it says who can give access.",
      }),
      noPermissionReason: t({
        id: "roles.no-permission.reason",
        message:
          "Ask a member with the Admin role to give you a role that includes roles:read.",
        comment:
          "Reason shown for the Request access button. roles:read is a permission key and stays untranslated.",
      }),
      lockedFeature: t({
        id: "roles.locked.feature",
        message: "Custom roles",
        comment:
          "Name of the feature that needs a higher plan. Shown before the plan name.",
      }),
      lockedLicense: t({
        id: "roles.locked.plan",
        message: "Enterprise",
        comment:
          "Name of the plan that includes custom roles. A product plan name: keep it unchanged.",
      }),
      lockedTitle: t({
        id: "roles.locked.title",
        message: "Custom roles aren’t in your plan",
        comment: "Heading of the state shown when the plan lacks custom roles.",
      }),
      lockedDescription: t({
        id: "roles.locked.description",
        message: "Viewing and creating roles here needs the Enterprise plan.",
        comment:
          "Body of the plan-locked state. Enterprise is a plan name and stays unchanged.",
      }),
      lockedAction: t({
        id: "roles.locked.action",
        message: "Contact sales",
        comment: "Link that opens an email to the sales team about the plan.",
      }),
      lockedHref: `mailto:sales@kurra.dev?subject=${encodeURIComponent(
        t({
          id: "roles.locked.mail-subject",
          message: "Enterprise plan for custom roles",
          comment: "Subject line of the email opened by Contact sales.",
        }),
      )}`,
      loadError: t({
        id: "roles.load-error",
        message: "Couldn’t load roles",
        comment: "Heading of the error shown when the role list fails to load.",
      }),
      entitlementError: t({
        id: "roles.entitlement-error",
        message: "Couldn’t check your plan",
        comment:
          "Heading of the error shown when kurra can’t tell whether the plan includes custom roles.",
      }),
      retry: t({
        id: "roles.retry",
        message: "Try again",
        comment: "Button that repeats a request that failed.",
      }),
      loading: t({
        id: "roles.loading",
        message: "Loading roles",
        comment: "Label of the spinner while roles load.",
      }),

      // List.
      listLabel: t({
        id: "roles.list-label",
        message: "Roles",
        comment: "Accessible name of the list of roles.",
      }),
      searchLabel: t({
        id: "roles.search-label",
        message: "Search roles and permissions",
        comment:
          "Accessible name of the search box above the role list. The search also matches the permissions a role grants.",
      }),
      searchPlaceholder: t({
        id: "roles.search-placeholder",
        message: "Name or permission",
        comment: "Placeholder in the role search box.",
      }),
      systemGroup: t({
        id: "roles.system-group",
        message: "System roles",
        comment: "Heading of the group of built-in roles in the list.",
      }),
      customGroup: t({
        id: "roles.custom-group",
        message: "Custom roles",
        comment: "Heading of the group of roles the tenant created.",
      }),
      permissionCount: (n: number) =>
        t({
          id: "roles.permission-count",
          message: plural(n, { one: "# permission", other: "# permissions" }),
          comment: "Number of permissions a role grants, shown under its name.",
        }),
      memberCount: (n: number, atLeast: boolean) =>
        atLeast
          ? t({
              id: "roles.member-count-at-least",
              message: plural(n, {
                one: "At least # member",
                other: "At least # members",
              }),
              comment:
                "Lower bound on how many members have a role, when the count stopped at a page limit.",
            })
          : t({
              id: "roles.member-count",
              message: plural(n, { one: "# member", other: "# members" }),
              comment: "Number of members who have a role.",
            }),
      noRoleMatchTitle: t({
        id: "roles.no-match.title",
        message: "No matches",
        comment: "Heading when the role search finds nothing.",
      }),
      noRoleMatchDescription: t({
        id: "roles.no-match.description",
        message:
          "No role or permission matches your search. Try a different word, or clear the search.",
        comment: "Body when the role search finds nothing.",
      }),
      clearSearch: t({
        id: "roles.clear-search",
        message: "Clear search",
        comment:
          "Button that empties the role search box. Search is a noun here.",
      }),
      noCustomRoles: t({
        id: "roles.no-custom-roles",
        message: "No custom roles yet.",
        comment:
          "Shown under the list when the tenant has no custom roles. A button to create one may follow.",
      }),
      noCustomRolesAction: t({
        id: "roles.no-custom-roles-action",
        message: "Create custom role",
        comment:
          "Button beside the no-custom-roles line that opens the create form.",
      }),

      // Detail.
      systemTag: t({
        id: "roles.system-tag",
        message: "System",
        comment: "Badge on a built-in role.",
      }),
      customTag: t({
        id: "roles.custom-tag",
        message: "Custom",
        comment: "Badge on a role the tenant created.",
      }),
      systemNote: t({
        id: "roles.system-note",
        message:
          "A system role can’t be edited. To grant different permissions, duplicate it as a custom role.",
        comment: "Note shown on the detail of a built-in role.",
      }),
      detailEmptyTitle: t({
        id: "roles.detail-empty.title",
        message: "Select a role",
        comment: "Heading of the detail area when no role is selected.",
      }),
      detailEmptyDescription: t({
        id: "roles.detail-empty.description",
        message: "Select a role to see the permissions it grants.",
        comment: "Body of the detail area when no role is selected.",
      }),
      notFoundTitle: t({
        id: "roles.not-found.title",
        message: "That role doesn’t exist",
        comment:
          "Heading when the role in the address no longer exists or isn’t in this tenant.",
      }),
      notFoundDescription: t({
        id: "roles.not-found.description",
        message:
          "It may have been deleted, or it belongs to another tenant. Select a role from the list.",
        comment: "Body of the role-not-found state.",
      }),
      edit: t({
        id: "roles.edit",
        message: "Edit role",
        comment: "Button that opens the form to edit a custom role.",
      }),
      editNoWrite: t({
        id: "roles.edit-no-write",
        message: "Editing a role needs the roles:write permission.",
        comment:
          "Reason the Edit role button isn’t available. roles:write is a permission key and stays untranslated.",
      }),
      duplicate: t({
        id: "roles.duplicate",
        message: "Duplicate role",
        comment:
          "Button that opens the create form filled with this role’s permissions.",
      }),
      duplicateNoWrite: t({
        id: "roles.duplicate-no-write",
        message: "Duplicating a role needs the roles:write permission.",
        comment:
          "Reason the Duplicate role button isn’t available. roles:write is a permission key and stays untranslated.",
      }),
      delete: t({
        id: "roles.delete",
        message: "Delete role",
        comment: "Menu item that deletes a custom role.",
      }),
      deleteNoWrite: t({
        id: "roles.delete-no-write",
        message: "Deleting a role needs the roles:write permission.",
        comment:
          "Reason the Delete role item isn’t available. roles:write is a permission key and stays untranslated.",
      }),
      deleteInUse: (members: number, tokens: number) => {
        if (members > 0 && tokens > 0)
          return t({
            id: "roles.delete-in-use.both",
            message: `${plural(members, { one: "# member", other: "# members" })} and ${plural(tokens, { one: "# token", other: "# tokens" })} have this role, so it can’t be deleted. Give the members another role first.`,
            comment:
              "Reason Delete role isn’t available. Both placeholders are counts with their noun.",
          });
        if (tokens > 0)
          return t({
            id: "roles.delete-in-use.tokens",
            message: plural(tokens, {
              one: "# token has this role, so it can’t be deleted.",
              other: "# tokens have this role, so it can’t be deleted.",
            }),
            comment:
              "Reason Delete role isn’t available when only tokens have the role.",
          });
        return t({
          id: "roles.delete-in-use.members",
          message: plural(members, {
            one: "# member has this role, so it can’t be deleted. Give them another role first.",
            other:
              "# members have this role, so it can’t be deleted. Give them another role first.",
          }),
          comment:
            "Reason Delete role isn’t available when only members have the role.",
        });
      },
      moreActions: t({
        id: "roles.more-actions",
        message: "More actions",
        comment:
          "Accessible name of the icon button that opens the menu with Delete role.",
      }),
      updated: t({
        id: "roles.updated",
        message: "Updated",
        comment: "Label of the time a role was last changed.",
      }),
      created: t({
        id: "roles.created",
        message: "Created",
        comment: "Label of the time a role was created.",
      }),
      members: t({
        id: "roles.members",
        message: "Members",
        comment: "Label of how many members have the role.",
      }),
      tokens: t({
        id: "roles.tokens",
        message: "Tokens",
        comment: "Label of how many tokens have the role.",
      }),
      tokenCount: (n: number) =>
        t({
          id: "roles.token-count",
          message: plural(n, { one: "# token", other: "# tokens" }),
          comment: "Number of tokens that have a role.",
        }),
      tokensNote: t({
        id: "roles.tokens-note",
        message: "Tokens with this role aren’t counted here.",
        comment:
          "Shown when this server doesn’t report how many tokens have a role.",
      }),
      noPermissions: t({
        id: "roles.no-permissions",
        message: "This role grants no permissions.",
        comment: "Shown on a role that has no permissions.",
      }),
      permissionsHeading: t({
        id: "roles.permissions-heading",
        message: "Permissions",
        comment: "Heading of the section listing what a role grants.",
      }),
      permissionsFiltered: (n: number) =>
        t({
          id: "roles.permissions-filtered",
          message: plural(n, {
            one: "Showing # permission that matches your search.",
            other: "Showing # permissions that match your search.",
          }),
          comment:
            "Shown above a role’s permissions when the page search narrows them.",
        }),
      permissionsFilterPlaceholder: t({
        id: "roles.permissions-filter-placeholder",
        message: "Key or description",
        comment: "Placeholder in the box that filters the permission list.",
      }),
      grantedCount: (granted: number, total: number) =>
        t({
          id: "roles.granted-count",
          message: `Granted: ${{ granted: format.number(granted) }} of ${{ total: format.number(total) }}`,
          comment:
            "Next to the Permissions heading: how many of all permissions the role grants, for example Granted: 12 of 40.",
        }),
      groupCount: (n: number) => format.number(n),
      noPermissionMatchTitle: t({
        id: "roles.permission-no-match.title",
        message: "No matches",
        comment: "Heading when the permission filter finds nothing.",
      }),
      noPermissionMatchDescription: t({
        id: "roles.permission-no-match.description",
        message:
          "No permission matches your filter. Try a different word, or clear the filter.",
        comment:
          "Body when the permission filter finds nothing. Filter is a noun here.",
      }),
      unknownPermission: t({
        id: "roles.unknown-permission",
        message: "This permission isn’t in the permission list.",
        comment:
          "Shown instead of a description for a permission this server doesn’t list.",
      }),
      notHeldDescription: (description: string) =>
        t({
          id: "roles.not-held-description",
          message: `${{ description }} You don’t have this permission.`,
          comment:
            "Description of a permission in the picker. The placeholder is the permission’s own sentence. The second sentence says the person choosing doesn’t hold it.",
        }),

      // Form.
      createTitle: t({
        id: "roles.create-title",
        message: "Create custom role",
        comment: "Heading of the create form.",
      }),
      editTitle: (name: string) =>
        t({
          id: "roles.edit-title",
          message: `Edit ${{ name }}`,
          comment:
            "Heading of the edit form. The placeholder is the role name.",
        }),
      createDescription: t({
        id: "roles.create-description",
        message:
          "Name the role and choose what it can do. It applies to this tenant only.",
        comment: "Description under the create form heading.",
      }),
      editDescription: t({
        id: "roles.edit-description",
        message:
          "Saving replaces the role’s permissions. The change applies to every member and token that has this role.",
        comment: "Description under the edit form heading.",
      }),
      tenantScope: (tenant: string) =>
        t({
          id: "roles.tenant-scope",
          message: `Tenant ${{ tenant }}`,
          comment:
            "Chip naming the tenant an action applies to. The placeholder is the tenant name.",
        }),
      submitCreate: t({
        id: "roles.submit-create",
        message: "Create role",
        comment: "Button that saves a new custom role.",
      }),
      submitSave: t({
        id: "roles.submit-save",
        message: "Save role",
        comment: "Button that saves changes to a custom role.",
      }),
      nameLabel: t({
        id: "roles.name-label",
        message: "Name",
        comment: "Label of the role name field.",
      }),
      nameDescription: t({
        id: "roles.name-description",
        message:
          "Must be unique in this tenant and different from every system role. Names aren’t case-sensitive.",
        comment: "Help text under the role name field.",
      }),
      descriptionLabel: t({
        id: "roles.description-label",
        message: "Description",
        comment: "Label of the role description field.",
      }),
      descriptionHelp: t({
        id: "roles.description-help",
        message: "What this role is for.",
        comment: "Help text under the role description field.",
      }),
      startFromLabel: t({
        id: "roles.start-from-label",
        message: "Start from",
        comment:
          "Label of the field that picks an existing role to copy permissions from.",
      }),
      startFromHelp: t({
        id: "roles.start-from-help",
        message:
          "Copies that role’s permissions into the list. Changing this replaces your current selection.",
        comment: "Help text under the Start from field.",
      }),
      startFromBlank: t({
        id: "roles.start-from-blank",
        message: "No permissions",
        comment:
          "Option in Start from that begins with every permission cleared.",
      }),
      startFromSystem: t({
        id: "roles.start-from-system",
        message: "System roles",
        comment: "Group heading in the Start from menu.",
      }),
      startFromCustom: t({
        id: "roles.start-from-custom",
        message: "Custom roles",
        comment: "Group heading in the Start from menu.",
      }),
      nameRequired: t({
        id: "roles.name-required",
        message: "Enter a name for the role.",
        comment: "Error under the name field when it is empty.",
      }),
      nameTooLong: (max: number) =>
        t({
          id: "roles.name-too-long",
          message: `Enter a name of ${{ max: format.number(max) }} characters or fewer.`,
          comment: "Error under the name field. The placeholder is the limit.",
        }),
      nameTaken: t({
        id: "roles.name-taken",
        message:
          "Another role already has this name. Role names aren’t case-sensitive, and a system role’s name can’t be reused.",
        comment: "Error under the name field when the name is in use.",
      }),
      pickerLegend: t({
        id: "roles.picker-legend",
        message: "Permissions",
        comment: "Heading of the permission picker in the role form.",
      }),
      pickerFilterLabel: t({
        id: "roles.picker-filter-label",
        message: "Filter permissions",
        comment:
          "Accessible name of the box that narrows the permission list. Filter is a verb here.",
      }),
      selectedSummary: (n: number, total: number) =>
        t({
          id: "roles.selected-summary",
          message: `${{ n: format.number(n) }} of ${{ total: format.number(total) }} selected`,
          comment:
            "How many permissions are chosen out of all that can be chosen.",
        }),
      groupSelect: t({
        id: "roles.group-select",
        message: "Select all",
        comment:
          "Button on a permission group that chooses every permission shown in it.",
      }),
      groupSelectLabel: (label: string) =>
        t({
          id: "roles.group-select-label",
          message: `Select all shown permissions in ${{ label }}`,
          comment:
            "Accessible name of the Select all button. The placeholder is the group name. It must start with the visible label.",
        }),
      groupClear: t({
        id: "roles.group-clear",
        message: "Clear",
        comment:
          "Button on a permission group that unchooses every permission shown in it. Clear is a verb.",
      }),
      groupClearLabel: (label: string) =>
        t({
          id: "roles.group-clear-label",
          message: `Clear all shown permissions in ${{ label }}`,
          comment:
            "Accessible name of the Clear button. The placeholder is the group name. It must start with the visible label.",
        }),
      groupSummary: (selected: number, total: number) =>
        t({
          id: "roles.group-summary",
          message: `${{ selected: format.number(selected) }} of ${{ total: format.number(total) }}`,
          comment:
            "Next to a permission group’s name: chosen permissions out of all in the group.",
        }),
      diffNone: (against: string | null) =>
        against === null
          ? t({
              id: "roles.diff-none-saved",
              message: "No differences from the saved role.",
              comment: "Shown in the edit form when nothing has changed.",
            })
          : t({
              id: "roles.diff-none-template",
              message: `No differences from ${{ against }}.`,
              comment:
                "Shown in the create form. The placeholder is the name of the role the permissions started from.",
            }),
      diffChanged: (against: string | null, added: number, removed: number) => {
        const a = format.number(added);
        const r = format.number(removed);
        if (against === null) {
          if (added > 0 && removed > 0)
            return t({
              id: "roles.diff-both-saved",
              message: `${{ added: a }} added and ${{ removed: r }} removed compared with the saved role.`,
              comment:
                "Summary of permission changes in the edit form. Both placeholders are counts.",
            });
          if (added > 0)
            return t({
              id: "roles.diff-added-saved",
              message: `${{ added: a }} added compared with the saved role.`,
              comment:
                "Summary of permission changes in the edit form. The placeholder is a count.",
            });
          return t({
            id: "roles.diff-removed-saved",
            message: `${{ removed: r }} removed compared with the saved role.`,
            comment:
              "Summary of permission changes in the edit form. The placeholder is a count.",
          });
        }
        if (added > 0 && removed > 0)
          return t({
            id: "roles.diff-both-template",
            message: `${{ added: a }} added and ${{ removed: r }} removed compared with ${{ against }}.`,
            comment:
              "Summary of permission changes in the create form. The counts come first. The last placeholder is a role name.",
          });
        if (added > 0)
          return t({
            id: "roles.diff-added-template",
            message: `${{ added: a }} added compared with ${{ against }}.`,
            comment:
              "Summary of permission changes in the create form. The first placeholder is a count, the second a role name.",
          });
        return t({
          id: "roles.diff-removed-template",
          message: `${{ removed: r }} removed compared with ${{ against }}.`,
          comment:
            "Summary of permission changes in the create form. The first placeholder is a count, the second a role name.",
        });
      },
      writeWithoutRead: (n: number) =>
        t({
          id: "roles.write-without-read",
          message: plural(n, {
            one: "This role grants a write permission without the matching read permission, so it can change what it can’t see:",
            other:
              "This role grants write permissions without the matching read permissions, so it can change what it can’t see:",
          }),
          comment:
            "Warning in the role form. A list of permission keys follows it after a colon. The number is how many keys are listed.",
        }),
      beyondYours: (n: number) =>
        t({
          id: "roles.beyond-yours",
          message: plural(n, {
            one: "You don’t have this permission, and kurra refuses to save a role that grants it:",
            other:
              "You don’t have these permissions, and kurra refuses to save a role that grants them:",
          }),
          comment:
            "Warning in the role form. A list of permission keys follows it after a colon. The number is how many keys are listed.",
        }),
      escalationTitle: t({
        id: "roles.escalation-title",
        message: "You can’t grant permissions you don’t have",
        comment:
          "Heading of the error shown when the server refuses a role that grants permissions the person lacks.",
      }),
      escalationBody: (n: number) =>
        t({
          id: "roles.escalation-body",
          message: plural(n, {
            one: "Deselect this permission, or ask someone who has it to save the role:",
            other:
              "Deselect these permissions, or ask someone who has them to save the role:",
          }),
          comment:
            "Body of the permission-escalation error. A list of the refused permission keys follows it after a colon. The number is how many keys are listed.",
        }),
      escalationSummary: t({
        id: "roles.escalation-summary",
        message: "The role grants permissions you don’t have.",
        comment:
          "Error summary at the top of the form when the server refuses a role for granting permissions the person lacks.",
      }),
      saveFailed: (reason: string) =>
        t({
          id: "roles.save-failed",
          message: `Couldn’t save the role. ${{ reason }}`,
          comment:
            "Error in the role form. The placeholder is a sentence saying why and what to do.",
        }),
      createdToast: (name: string) =>
        t({
          id: "roles.created-toast",
          message: `Role ${{ name }} created`,
          comment:
            "Notification after a role is created. The placeholder is the role name.",
        }),
      savedToast: (name: string) =>
        t({
          id: "roles.saved-toast",
          message: `Role ${{ name }} saved`,
          comment:
            "Notification after a role is saved. The placeholder is the role name.",
        }),

      // Delete.
      deleteTitle: t({
        id: "roles.delete-title",
        message: "Delete role?",
        comment: "Heading of the confirmation to delete a custom role.",
      }),
      deleteConsequence: t({
        id: "roles.delete-consequence",
        message:
          "kurra refuses to delete a role while a member or token has it.",
        comment: "Consequence listed in the delete confirmation.",
      }),
      deleteConfirm: t({
        id: "roles.delete-confirm",
        message: "Delete role",
        comment: "Button that confirms deleting the role.",
      }),
      deleted: (name: string) =>
        t({
          id: "roles.deleted-toast",
          message: `Role ${{ name }} deleted`,
          comment:
            "Notification after a role is deleted. The placeholder is the role name.",
        }),
      deleteFailed: (name: string, reason: string) =>
        t({
          id: "roles.delete-failed",
          message: `Couldn’t delete ${{ name }}. ${{ reason }}`,
          comment:
            "Error in the delete confirmation. The first placeholder is the role name, the second a sentence saying why and what to do.",
        }),
      deleteInUseServer: t({
        id: "roles.delete-in-use-server",
        message:
          "A member or token still has this role, so it can’t be deleted. Give any members another role, then try again.",
        comment:
          "Error in the delete confirmation when the server refuses because the role is still in use.",
      }),

      /** The name to show for a role: system roles have fixed display names, custom roles show their own. */
      roleName: (role: { name: string; is_system: boolean }) =>
        role.is_system && isSystemRoleName(role.name)
          ? roleNames[role.name]
          : role.name,
      /** One-line summary of a system role, or undefined for any other name. */
      systemBlurb: (name: string): string | undefined =>
        isSystemRoleName(name) ? blurbs[name] : undefined,
    };
  }, [t, format]);
}

export type RolesMessages = ReturnType<typeof useRolesMessages>;
