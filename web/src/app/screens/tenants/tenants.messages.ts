import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import { useRolesMessages } from "../roles/roles.messages";

/** Used for the route key and the title bar, which are not shown as page copy. */
export const TENANTS_ROUTE_KEY = "organization/tenants";

export type TenantsMessages = ReturnType<typeof useTenantsMessages>;

/** Copy for Organization > Tenants. Every string is a message; nothing is assembled from fragments. */
export function useTenantsMessages() {
  const { t } = useLingui();
  const format = useFormat();
  const roles = useRolesMessages();
  return useMemo(
    () => ({
      roleName: (name: string) => roles.roleName({ name, is_system: true }),
      pageTitle: t({
        id: "tenants.page-title",
        message: "Tenants",
        comment:
          "Heading of the page that lists the tenants of an organization. A tenant is a workspace with its own registries, credentials and members.",
      }),
      documentTitle: t({
        id: "tenants.document-title",
        message: "Tenants | Kurra",
        comment:
          "Browser tab title of the tenants page. Kurra is the product name.",
      }),
      scope: (organization: string) =>
        t({
          id: "tenants.scope",
          message: `Organization ${{ organization }}`,
          comment:
            "Chip naming the organization that the tenants belong to. The placeholder is the organization name.",
        }),

      // Gates.
      noPermissionTitle: t({
        id: "tenants.no-permission-title",
        message: "You can't view tenants",
        comment:
          "Title shown when the signed-in person lacks the permission to read the tenants of the organization.",
      }),
      noPermissionDescription: t({
        id: "tenants.no-permission-description",
        message:
          "Viewing tenants needs the org_tenants:read permission. It comes from an organization role, which an organization owner can grant.",
        comment:
          "Body of the no-permission state. org_tenants:read is a permission key shown as written and must not be translated.",
      }),
      needsWrite: t({
        id: "tenants.needs-write",
        message: "Needs the org_tenants:write permission.",
        comment:
          "Reason an action is not available. org_tenants:write is a permission key shown as written and must not be translated.",
      }),

      // Actions.
      addAction: t({
        id: "tenants.add-action",
        message: "Add tenant",
        comment: "Button that opens the dialog to add a tenant.",
      }),
      refreshAction: t({
        id: "tenants.refresh-action",
        message: "Refresh",
        comment: "Button that reloads the list of tenants. Refresh is a verb.",
      }),
      renameAction: t({
        id: "tenants.rename-action",
        message: "Rename tenant",
        comment:
          "Button and menu item that opens the dialog to rename a tenant.",
      }),
      switchAction: t({
        id: "tenants.switch-action",
        message: "Switch to this tenant",
        comment:
          "Button and menu item that moves the person's session into the tenant, so they work in it.",
      }),
      grantAction: t({
        id: "tenants.grant-action",
        message: "Give access",
        comment:
          "Button and menu item that opens the dialog to give a person an account and a role in the tenant.",
      }),
      deleteAction: t({
        id: "tenants.delete-action",
        message: "Delete tenant",
        comment: "Button and menu item that starts deleting a tenant.",
      }),
      openDetails: t({
        id: "tenants.open-details",
        message: "Open details",
        comment: "Row menu item that opens the details panel of a tenant.",
      }),
      copySlug: t({
        id: "tenants.copy-slug",
        message: "Copy slug",
        comment:
          "Row menu item and accessible name of the button that copies the slug of a tenant. The slug is its short, unique identifier.",
      }),
      copyId: t({
        id: "tenants.copy-id",
        message: "Copy ID",
        comment:
          "Accessible name of the button that copies a tenant's identifier. ID is short for identifier.",
      }),
      copiedSlug: t({
        id: "tenants.copied-slug",
        message: "Slug copied",
        comment: "Notification after the slug of a tenant was copied.",
      }),
      copyFailed: t({
        id: "tenants.copy-failed",
        message: "Couldn't copy the slug. Select it and copy it yourself.",
        comment: "Notification when copying to the clipboard failed.",
      }),
      retry: t({
        id: "tenants.retry",
        message: "Try again",
        comment: "Button that repeats a request that failed.",
      }),

      // Switching.
      switchCurrent: t({
        id: "tenants.switch-current",
        message: "You're already working in this tenant.",
        comment:
          "Reason the switch action is not available for the tenant the person is working in.",
      }),
      switchNoAccount: t({
        id: "tenants.switch-no-account",
        message:
          "You don't have an account in this tenant. Give yourself access first, then switch.",
        comment:
          "Reason the switch action is not available: the person has no account in that tenant.",
      }),
      switchFailed: (reason: string) =>
        t({
          id: "tenants.switch-failed",
          message: `Couldn't switch tenants. ${{ reason }}`,
          comment:
            "Notification when switching tenants failed. The placeholder is the reason, a sentence.",
        }),
      deleteCurrent: t({
        id: "tenants.delete-current",
        message:
          "You're working in this tenant. Switch to another tenant first, then delete this one.",
        comment:
          "Reason the delete action is not available for the tenant the person is working in.",
      }),

      // Limit.
      tenantsChip: (used: number, max: number) =>
        t({
          id: "tenants.tenants-chip",
          message: `${{ used: format.number(used) }} of ${plural(max, { one: "# tenant", other: "# tenants" })}`,
          comment:
            "Header chip: tenants in use out of the number the organization can have. The first placeholder is the tenants in use, the second the limit with the noun.",
        }),
      tenantsChipNote: t({
        id: "tenants.tenants-chip-note",
        message: "The most tenants this organization can have.",
        comment: "Tooltip on the tenant count in the page header.",
      }),
      atLimit: (max: number) =>
        t({
          id: "tenants.at-limit",
          message: plural(max, {
            one: "Your organization can have # tenant, and that limit is reached. Delete a tenant, or ask about your plan.",
            other:
              "Your organization can have # tenants, and that limit is reached. Delete a tenant, or ask about your plan.",
          }),
          comment:
            "Reason the add action is not available because the organization has as many tenants as its plan allows. The number is the limit.",
        }),
      limitReachedServer: t({
        id: "tenants.limit-reached-server",
        message:
          "Your organization has reached its tenant limit. Delete a tenant, or ask about your plan.",
        comment:
          "Message in the add dialog when the server refuses because the tenant limit is reached.",
      }),

      // Toolbar and table.
      filtersLabel: t({
        id: "tenants.filters-label",
        message: "Filter tenants",
        comment:
          "Accessible name of the toolbar that narrows the list. Filter is a verb here.",
      }),
      searchLabel: t({
        id: "tenants.search-label",
        message: "Search tenants",
        comment: "Accessible name of the search field above the list.",
      }),
      searchPlaceholder: t({
        id: "tenants.search-placeholder",
        message: "Search name or slug",
        comment: "Placeholder of the search field above the list of tenants.",
      }),
      searchChip: (q: string) =>
        t({
          id: "tenants.search-chip",
          message: `Search: ${{ q }}`,
          comment:
            "Applied filter chip for the search text. The placeholder is what was typed.",
        }),
      tableLabel: t({
        id: "tenants.table-label",
        message: "Tenants",
        comment: "Accessible name of the table of tenants.",
      }),
      resultsHeading: t({
        id: "tenants.results-heading",
        message: "Tenants",
        comment: "Hidden heading above the table of tenants.",
      }),
      rowLabel: (name: string, slug: string) =>
        t({
          id: "tenants.row-label",
          message: `${{ name }}, ${{ slug }}`,
          comment:
            "Accessible name of a table row. The first placeholder is the name of the tenant, the second is its slug.",
        }),
      rowLabelCurrent: (name: string, slug: string) =>
        t({
          id: "tenants.row-label-current",
          message: `${{ name }}, ${{ slug }}, current tenant`,
          comment:
            "Accessible name of the table row of the tenant the person is working in. The first placeholder is the name, the second is the slug.",
        }),
      colName: t({
        id: "tenants.col-name",
        message: "Name",
        comment: "Column header: the name of the tenant.",
      }),
      colSlug: t({
        id: "tenants.col-slug",
        message: "Slug",
        comment:
          "Column header: the slug of the tenant, its short unique identifier that is set once and never changes.",
      }),
      colMembers: t({
        id: "tenants.col-members",
        message: "Members",
        comment:
          "Column header: how many people have an account in the tenant.",
      }),
      colCreated: t({
        id: "tenants.col-created",
        message: "Created",
        comment: "Column header: when the tenant was created.",
      }),
      colActions: t({
        id: "tenants.col-actions",
        message: "Actions",
        comment: "Column header of the row menu.",
      }),
      currentTag: t({
        id: "tenants.current-tag",
        message: "Current",
        comment:
          "Tag next to the tenant the person is working in right now. It is the tenant their session is in.",
      }),
      resultAnnouncement: (n: number) =>
        t({
          id: "tenants.result-announcement",
          message: plural(n, {
            0: "No tenants match",
            one: "# tenant matches",
            other: "# tenants match",
          }),
          comment:
            "Spoken after the search changes the list. The number is how many tenants match.",
        }),

      // States.
      emptyTitle: t({
        id: "tenants.empty-title",
        message: "No tenants yet",
        comment: "Title of the empty state before any tenant exists.",
      }),
      emptyDescription: t({
        id: "tenants.empty-description",
        message:
          "Add a tenant for each team or environment that needs its own registries, credentials and members.",
        comment:
          "Body of the first-use empty state, at most 140 characters in English.",
      }),
      noMatchTitle: t({
        id: "tenants.no-match-title",
        message: "No matching tenants",
        comment: "Title when the search matches nothing.",
      }),
      loadErrorTitle: t({
        id: "tenants.load-error-title",
        message: "Couldn't load tenants",
        comment:
          "Bold title of the error above the table. The reason follows it.",
      }),
      notFoundTitle: t({
        id: "tenants.not-found-title",
        message: "Tenant not found",
        comment:
          "Title of the warning when the requested tenant doesn't exist.",
      }),
      notFoundDescription: t({
        id: "tenants.not-found-description",
        message: "It was deleted, or it belongs to another organization.",
        comment: "Body of the not found warning. It refers to the tenant.",
      }),
      notFoundAction: t({
        id: "tenants.not-found-action",
        message: "Back to tenants",
        comment:
          "Button that closes the not found warning and returns to the list.",
      }),

      // Drawer.
      drawerDescription: t({
        id: "tenants.drawer-description",
        message:
          "A tenant is a workspace with its own registries, credentials, members and bucket.",
        comment: "Description under the name in the details panel of a tenant.",
      }),
      factName: t({
        id: "tenants.fact-name",
        message: "Name",
        comment: "Label of the tenant's name in the details panel.",
      }),
      factSlug: t({
        id: "tenants.fact-slug",
        message: "Slug",
        comment: "Label of the tenant's slug in the details panel.",
      }),
      slugNote: t({
        id: "tenants.slug-note",
        message: "Set when the tenant was added. It can't change.",
        comment: "Note under the slug in the details panel.",
      }),
      factId: t({
        id: "tenants.fact-id",
        message: "ID",
        comment:
          "Label of the tenant's identifier in the details panel. ID is short for identifier.",
      }),
      factCreated: t({
        id: "tenants.fact-created",
        message: "Created",
        comment: "Label of the date the tenant was created.",
      }),
      factMembers: t({
        id: "tenants.fact-members",
        message: "Members",
        comment: "Label of how many people have an account in the tenant.",
      }),
      membersNote: t({
        id: "tenants.members-note",
        message: "People with an account in this tenant, whatever their role.",
        comment: "Note under the member count in the details panel.",
      }),
      factCurrent: t({
        id: "tenants.fact-current",
        message: "Your session",
        comment:
          "Label in the details panel for whether the person is working in this tenant.",
      }),
      currentYes: t({
        id: "tenants.current-yes",
        message: "You're working in this tenant.",
        comment: "Value in the details panel for the tenant the person is in.",
      }),
      currentNo: t({
        id: "tenants.current-no",
        message: "You're working in a different tenant.",
        comment:
          "Value in the details panel for a tenant the person is not working in.",
      }),
      factLimit: t({
        id: "tenants.fact-limit",
        message: "Tenant limit",
        comment:
          "Label in the details panel for how many tenants the organization uses out of its limit.",
      }),
      drawerNoAccount: t({
        id: "tenants.drawer-no-account",
        message:
          "You don't have an account in this tenant yet. Give yourself access to work in it.",
        comment:
          "Note in the details panel when the person has no account in the tenant, so they cannot switch into it.",
      }),

      // Add.
      addTitle: t({
        id: "tenants.add-title",
        message: "Add tenant",
        comment: "Title of the dialog that adds a tenant.",
      }),
      addDescription: t({
        id: "tenants.add-description",
        message:
          "A tenant is a workspace with its own registries, credentials, members and bucket. A new tenant starts empty, and you aren't a member of it until you give yourself access.",
        comment: "Description in the add dialog.",
      }),
      addDescriptionSso: t({
        id: "tenants.add-description-sso",
        message:
          "A tenant is a workspace with its own registries, credentials, members and bucket. A new tenant starts empty. Add a sign-in rule for it: the people it matches, you included, get access and see it in the tenant switcher the next time they sign in.",
        comment:
          "Description in the add dialog when single sign-on decides who gets into each tenant. A sign-in rule maps an identity provider group to a role in the tenant. The tenant switcher is the menu in the top bar.",
      }),
      addSubmit: t({
        id: "tenants.add-submit",
        message: "Add tenant",
        comment: "Button that creates the new tenant.",
      }),
      added: (name: string) =>
        t({
          id: "tenants.added",
          message: `Tenant ${{ name }} added`,
          comment: "Notification after adding. The placeholder is the name.",
        }),
      addFailed: t({
        id: "tenants.add-failed",
        message: "Couldn't add the tenant.",
        comment:
          "First sentence of the error in the add dialog. The reason follows it.",
      }),
      nameLabel: t({
        id: "tenants.name-label",
        message: "Name",
        comment: "Form label for the name of the tenant.",
      }),
      nameHelp: t({
        id: "tenants.name-help",
        message: "Shown in the tenant switcher. You can rename it later.",
        comment: "Helper text under the name field.",
      }),
      slugLabel: t({
        id: "tenants.slug-label",
        message: "Slug (optional)",
        comment:
          "Form label for the slug of the tenant, its short unique identifier. It is optional.",
      }),
      slugHelp: t({
        id: "tenants.slug-help",
        message:
          "Lowercase letters, digits and hyphens. It can't change later. Leave it empty and Kurra builds one from the name, with a short random ending.",
        comment:
          "Helper text under the slug field. Kurra is the product name. The slug is the tenant's short unique identifier.",
      }),
      slugInvalid: t({
        id: "tenants.slug-invalid",
        message:
          "Use lowercase letters, digits and hyphens, starting and ending with a letter or digit.",
        comment: "Validation message for a slug with characters it can't hold.",
      }),
      slugTooLong: (max: number) =>
        t({
          id: "tenants.slug-too-long",
          message: `Use ${{ max: format.number(max) }} characters or fewer.`,
          comment:
            "Validation message for a slug that is too long. The placeholder is the limit.",
        }),
      nameRequired: t({
        id: "tenants.name-required",
        message: "Enter a name.",
        comment: "Validation message for an empty name.",
      }),
      nameTooLong: (max: number) =>
        t({
          id: "tenants.name-too-long",
          message: `Use ${{ max: format.number(max) }} characters or fewer.`,
          comment:
            "Validation message for a name that is too long. The placeholder is the limit.",
        }),

      // Rename.
      renameTitle: (name: string) =>
        t({
          id: "tenants.rename-title",
          message: `Rename ${{ name }}`,
          comment:
            "Title of the dialog that renames a tenant. The placeholder is its current name.",
        }),
      renameDescription: t({
        id: "tenants.rename-description",
        message:
          "The new name shows everywhere the tenant is listed. Its slug stays the same.",
        comment: "Description in the rename dialog.",
      }),
      renameSubmit: t({
        id: "tenants.rename-submit",
        message: "Save name",
        comment: "Button that saves the new name of the tenant.",
      }),
      renamed: (name: string) =>
        t({
          id: "tenants.renamed",
          message: `Renamed to ${{ name }}`,
          comment:
            "Notification after renaming. The placeholder is the new name.",
        }),
      renameNothing: t({
        id: "tenants.rename-nothing",
        message: "You haven't changed the name.",
        comment: "Shown when saving in the rename dialog with the same name.",
      }),
      renameFailed: t({
        id: "tenants.rename-failed",
        message: "Couldn't rename the tenant.",
        comment:
          "First sentence of the error in the rename dialog. The reason follows it.",
      }),
      gone: t({
        id: "tenants.gone",
        message: "That tenant no longer exists. Refresh the list.",
        comment:
          "Reason shown when the tenant was deleted while a dialog about it was open.",
      }),

      // Give access.
      grantTitle: (name: string) =>
        t({
          id: "tenants.grant-title",
          message: `Give access to ${{ name }}`,
          comment:
            "Title of the dialog that gives a person an account in a tenant. The placeholder is the tenant name.",
        }),
      grantDescription: t({
        id: "tenants.grant-description",
        message:
          "Choose someone who already has an account in this organization, and the role they get in this tenant.",
        comment: "Description in the give access dialog.",
      }),
      grantSubmit: t({
        id: "tenants.grant-submit",
        message: "Give access",
        comment: "Button that gives the chosen person a role in the tenant.",
      }),
      personLabel: t({
        id: "tenants.person-label",
        message: "Person",
        comment: "Form label for the person who gets access.",
      }),
      personHelp: t({
        id: "tenants.person-help",
        message:
          "People with an account in another tenant of this organization. To bring in someone new, invite them from the tenant's Members page.",
        comment:
          "Helper text under the person field. Members is the name of a page.",
      }),
      personRequired: t({
        id: "tenants.person-required",
        message: "Choose a person.",
        comment: "Validation message when no person was chosen.",
      }),
      roleLabel: t({
        id: "tenants.role-label",
        message: "Role",
        comment: "Form label for the role the person gets in the tenant.",
      }),
      roleHelp: t({
        id: "tenants.role-help",
        message:
          "What they can do in this tenant. You can change it later from the tenant's Members page.",
        comment: "Helper text under the role field. Members is a page name.",
      }),
      roleRequired: t({
        id: "tenants.role-required",
        message: "Choose a role.",
        comment: "Validation message when no role was chosen.",
      }),
      noCandidates: t({
        id: "tenants.no-candidates",
        message:
          "Everyone in the organization already has an account in this tenant.",
        comment:
          "Shown in the give access dialog and as the reason the action is not available when nobody is left to choose.",
      }),
      grantNeedsPeople: t({
        id: "tenants.grant-needs-people",
        message:
          "The list of people couldn't be loaded, so there is no one to choose. Refresh to try again.",
        comment: "Reason the give access action is not available.",
      }),
      loadingPeople: t({
        id: "tenants.loading-people",
        message: "Loading people",
        comment: "Status text while the list of people loads.",
      }),
      granted: (email: string, role: string, tenant: string) =>
        t({
          id: "tenants.granted",
          message: `${{ email }} now has the ${{ role }} role in ${{ tenant }}`,
          comment:
            "Notification after giving access. The placeholders are the email, the role name and the tenant name.",
        }),
      grantFailed: t({
        id: "tenants.grant-failed",
        message: "Couldn't give access.",
        comment:
          "First sentence of the error in the give access dialog. The reason follows it.",
      }),
      grantBadEmail: t({
        id: "tenants.grant-bad-email",
        message: "That person isn't in this organization.",
        comment: "Field error when the server refuses the person's email.",
      }),
      grantBadRole: t({
        id: "tenants.grant-bad-role",
        message: "That role isn't available for this tenant.",
        comment: "Field error when the server refuses the role.",
      }),

      // Delete.
      deleteTitle: (name: string) =>
        t({
          id: "tenants.delete-title",
          message: `Delete ${{ name }}?`,
          comment:
            "Title of the delete confirmation. The placeholder is the name of the tenant.",
        }),
      deleteConsequenceAccess: t({
        id: "tenants.delete-consequence-access",
        message:
          "Its sessions and API tokens stop working at once, and nobody can sign in to it.",
        comment: "Consequence listed in the delete confirmation.",
      }),
      deleteConsequenceMembers: (n: number) =>
        t({
          id: "tenants.delete-consequence-members",
          message: plural(n, {
            0: "It has no members, so nobody loses access.",
            one: "# person loses their account in it. Their accounts in other tenants stay.",
            other:
              "# people lose their accounts in it. Their accounts in other tenants stay.",
          }),
          comment:
            "Consequence listed in the delete confirmation. The number is how many people have an account in the tenant.",
        }),
      deleteConsequenceLimit: t({
        id: "tenants.delete-consequence-limit",
        message: "It stops counting toward your organization's tenant limit.",
        comment: "Consequence listed in the delete confirmation.",
      }),
      deleteConsequenceSlug: t({
        id: "tenants.delete-consequence-slug",
        message: "Its slug stays reserved until the tenant is purged.",
        comment:
          "Consequence listed in the delete confirmation. The slug is the tenant's short unique identifier.",
      }),
      deleteClientImpact: t({
        id: "tenants.delete-client-impact",
        message:
          "Package managers and CI jobs that use this tenant's registries or tokens stop working.",
        comment: "Impact on package clients, shown in the delete confirmation.",
      }),
      recordedInAudit: t({
        id: "tenants.recorded-in-audit",
        message: "Recorded in the audit log.",
        comment: "Last line of a confirmation: the action is audited.",
      }),
      deleteConfirm: t({
        id: "tenants.delete-confirm",
        message: "Delete tenant",
        comment: "Button that deletes the tenant.",
      }),
      deleteFailed: (name: string) =>
        t({
          id: "tenants.delete-failed",
          message: `Couldn't delete ${{ name }}.`,
          comment:
            "First sentence of the error in the delete confirmation. The reason follows it. The placeholder is the name.",
        }),
      deleted: (name: string) =>
        t({
          id: "tenants.deleted",
          message: `${{ name }} deleted`,
          comment: "Notification after deleting. The placeholder is the name.",
        }),
      deleteGone: t({
        id: "tenants.delete-gone",
        message: "That tenant was already deleted.",
        comment: "Reason shown when deleting finds the tenant already gone.",
      }),
      deleteConsequenceDataRestorable: t({
        id: "tenants.delete-consequence-data-restorable",
        message:
          "Its registries, upstream credentials and bucket settings are kept but become unreachable until it is restored.",
        comment: "Consequence listed in the delete confirmation.",
      }),
      deleteConsequenceRestore: t({
        id: "tenants.delete-consequence-restore",
        message:
          "An organization owner can restore it later, but nobody has access until it's granted again, and its tokens stay revoked.",
        comment: "Consequence listed in the delete confirmation.",
      }),

      // Counts.
      colRegistries: t({
        id: "tenants.col-registries",
        message: "Registries",
        comment:
          "Column header: how many registries (mirrors and hosted) the tenant has.",
      }),
      factRegistries: t({
        id: "tenants.fact-registries",
        message: "Registries",
        comment:
          "Label in the details panel for the number of registries in the tenant.",
      }),
      registriesNote: t({
        id: "tenants.registries-note",
        message: "Mirrors and hosted registries that haven't been removed.",
        comment: "Note under the registry count in the details panel.",
      }),

      // Removed tenants.
      filterRemoved: t({
        id: "tenants.filter-removed",
        message: "Removed",
        comment:
          "Name of the toolbar filter that adds removed (deleted) tenants to the list.",
      }),
      filterRemovedOption: t({
        id: "tenants.filter-removed-option",
        message: "Show removed tenants",
        comment: "Option of the filter that adds removed tenants to the list.",
      }),
      removedChip: t({
        id: "tenants.removed-chip",
        message: "Showing removed tenants",
        comment: "Applied-filter chip while removed tenants are listed.",
      }),
      statusRemoved: t({
        id: "tenants.status-removed",
        message: "Removed",
        comment:
          "Status of a tenant that has been removed (deleted) and can still be restored. One word.",
      }),
      statusPurging: t({
        id: "tenants.status-purging",
        message: "Purging",
        comment:
          "Status of a removed tenant whose purge has started: it can't be restored and the purge can be repeated until it finishes. One word.",
      }),
      factStatus: t({
        id: "tenants.fact-status",
        message: "Status",
        comment:
          "Label in the details panel for whether the tenant is removed or being purged.",
      }),
      factRemoved: t({
        id: "tenants.fact-removed",
        message: "Removed",
        comment:
          "Label in the details panel for when the tenant was removed (deleted).",
      }),
      removedBanner: t({
        id: "tenants.removed-banner",
        message:
          "This tenant was removed. Restoring it brings back its registries and settings, but not anyone's access: that has to be granted again.",
        comment: "Banner in the details panel of a removed tenant.",
      }),
      purgingBanner: t({
        id: "tenants.purging-banner",
        message:
          "This tenant is being purged in the background, so it can't be restored. It leaves the list when the purge finishes.",
        comment:
          "Banner in the details panel of a tenant whose purge has started.",
      }),
      restoreAction: t({
        id: "tenants.restore-action",
        message: "Restore tenant",
        comment:
          "Button and menu item that opens the dialog to restore a removed tenant.",
      }),
      restoreTitle: (name: string) =>
        t({
          id: "tenants.restore-title",
          message: `Restore ${{ name }}`,
          comment:
            "Title of the restore dialog. The placeholder is the name of the tenant.",
        }),
      restoreDescription: t({
        id: "tenants.restore-description",
        message:
          "The tenant, its registries and its settings come back. Its tokens stay revoked and its members are removed, so nobody has access until you grant it again. It counts toward your tenant limit again.",
        comment: "Description in the restore dialog.",
      }),
      restoreSubmit: t({
        id: "tenants.restore-submit",
        message: "Restore tenant",
        comment: "Button that restores the tenant.",
      }),
      restoreFailed: t({
        id: "tenants.restore-failed",
        message: "Couldn't restore the tenant.",
        comment:
          "First sentence of the error in the restore dialog. The reason follows it.",
      }),
      restored: (name: string) =>
        t({
          id: "tenants.restored",
          message: `${{ name }} restored`,
          comment:
            "Notification after restoring a tenant. The placeholder is the name.",
        }),
      restorePurging: t({
        id: "tenants.restore-purging",
        message: "A purge of this tenant has started, so it can't be restored.",
        comment:
          "Reason shown when restoring is refused because a purge of the tenant has started.",
      }),
      restoreGone: t({
        id: "tenants.restore-gone",
        message: "That tenant isn't removed, or no longer exists.",
        comment: "Reason shown when restoring finds nothing to restore.",
      }),
      restoreAtLimit: t({
        id: "tenants.restore-at-limit",
        message:
          "Your organization has reached its tenant limit, so a tenant can't be restored. Delete a tenant, or ask about your plan.",
        comment:
          "Reason shown when restoring is refused because the tenant limit is reached.",
      }),

      // Add me.
      addMeLabel: t({
        id: "tenants.add-me-label",
        message: "Add me as",
        comment:
          "Label of the field in the add dialog that adds the person creating the tenant to it with a role.",
      }),
      addMeNone: t({
        id: "tenants.add-me-none",
        message: "Don't add me",
        comment: "Option of the add-me field: the creator is not added.",
      }),
      addMeHelp: t({
        id: "tenants.add-me-help",
        message:
          "Gives you an account in the new tenant with this role. You can only choose a role whose permissions you hold.",
        comment: "Helper text under the add-me field.",
      }),
      addSlugTaken: t({
        id: "tenants.add-slug-taken",
        message: "Another tenant already uses that slug. Try again.",
        comment:
          "Reason shown when creating is refused because the slug is taken and the server gave no detail.",
      }),

      // Purge.
      purgeAction: t({
        id: "tenants.purge-action",
        message: "Purge tenant",
        comment:
          "Button and menu item that opens the confirmation to permanently delete a removed tenant.",
      }),
      purgeTitle: (name: string) =>
        t({
          id: "tenants.purge-title",
          message: `Purge ${{ name }}?`,
          comment:
            "Title of the purge confirmation. The placeholder is the name of the tenant.",
        }),
      purgeConsequenceData: t({
        id: "tenants.purge-consequence-data",
        message:
          "Its registries, artifacts, credentials, tokens, members and settings are deleted for good, along with the objects stored for its registries.",
        comment: "Consequence listed in the purge confirmation.",
      }),
      purgeConsequenceBackground: t({
        id: "tenants.purge-consequence-background",
        message:
          "This happens in the background and can't be undone or stopped. The tenant shows as purging until it is gone.",
        comment: "Consequence listed in the purge confirmation.",
      }),
      purgeConsequenceBucket: t({
        id: "tenants.purge-consequence-bucket",
        message: "The tenant's own bucket itself is not touched.",
        comment:
          "Consequence listed in the purge confirmation. A bucket is the object storage the tenant's content is kept in.",
      }),
      purgeConsequenceAudit: t({
        id: "tenants.purge-consequence-audit",
        message: "Its audit events are kept.",
        comment: "Consequence listed in the purge confirmation.",
      }),
      purgeConsequenceSlug: t({
        id: "tenants.purge-consequence-slug",
        message:
          "Its slug becomes free for a new tenant once the purge finishes.",
        comment:
          "Consequence listed in the purge confirmation. The slug is the tenant's short unique identifier.",
      }),
      purgeConsequenceFinal: t({
        id: "tenants.purge-consequence-final",
        message: "It can never be restored.",
        comment: "Consequence listed in the purge confirmation.",
      }),
      purgeClientImpact: t({
        id: "tenants.purge-client-impact",
        message:
          "Package managers and CI jobs that used this tenant's registries or tokens are already cut off, and can't be brought back.",
        comment: "Impact on package clients, shown in the purge confirmation.",
      }),
      purgeConfirm: t({
        id: "tenants.purge-confirm",
        message: "Purge tenant",
        comment: "Button that permanently deletes the removed tenant.",
      }),
      purgeFailed: (name: string) =>
        t({
          id: "tenants.purge-failed",
          message: `Couldn't purge ${{ name }}.`,
          comment:
            "First sentence of the error in the purge confirmation. The reason follows it. The placeholder is the name.",
        }),
      purgeStarted: (name: string) =>
        t({
          id: "tenants.purge-started",
          message: `Purge of ${{ name }} started. It finishes in the background.`,
          comment:
            "Notification after a purge was accepted. The placeholder is the name.",
        }),
      purged: (name: string) =>
        t({
          id: "tenants.purged",
          message: `${{ name }} purged`,
          comment:
            "Notification when a purge in the background has finished and the tenant is gone. The placeholder is the name.",
        }),
      purgeGone: t({
        id: "tenants.purge-gone",
        message: "That tenant was already purged.",
        comment: "Reason shown when purging finds the tenant already gone.",
      }),
      purgeNotDeleted: t({
        id: "tenants.purge-not-deleted",
        message:
          "That tenant isn't deleted, so it can't be purged. Delete it first.",
        comment:
          "Reason shown when purging is refused because the tenant is still live.",
      }),
      purgeUnsupported: t({
        id: "tenants.purge-unsupported",
        message:
          "Storage here can't delete a tenant's content, so the tenant can't be purged.",
        comment:
          "Reason shown when purging is refused because the storage can't delete a tenant's objects.",
      }),
      purgeRetry: t({
        id: "tenants.purge-retry",
        message: "Try again in a moment.",
        comment: "Shown after a purge could not be started.",
      }),
    }),
    [t, format, roles],
  );
}
