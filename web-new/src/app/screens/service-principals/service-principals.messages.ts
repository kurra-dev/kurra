import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import { useRolesMessages } from "../roles/roles.messages";

/** Used for the route key and the title bar, which are not shown as page copy. */
export const SERVICE_PRINCIPALS_ROUTE_KEY = "access/service-principals";

/** Copy for Access > Service principals. Every string is a message; nothing is assembled from fragments. */
export function useServicePrincipalsMessages() {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      // Page.
      pageTitle: t({
        id: "service-principals.page-title",
        message: "Service principals",
        comment:
          "Page heading. A service principal is a machine identity owned by the tenant, for CI jobs and other automation. It owns its own tokens.",
      }),
      documentTitle: t({
        id: "service-principals.document-title",
        message: "Service principals | kurra",
        comment:
          "Browser tab title. kurra is the product name and stays untranslated.",
      }),
      detailDocumentTitle: (name: string) =>
        t({
          id: "service-principals.detail-document-title",
          message: `${name} | Service principals | kurra`,
          comment:
            "Browser tab title of one service principal's page. The placeholder is its name. kurra stays untranslated.",
        }),
      formDocumentTitle: (name: string) =>
        t({
          id: "service-principals.form-document-title",
          message: `Create token for ${name} | kurra`,
          comment:
            "Browser tab title of the page that creates a token for a service principal. The placeholder is its name. kurra stays untranslated.",
        }),
      description: (tenant: string) =>
        t({
          id: "service-principals.description",
          message: `Machine identities of ${tenant} for CI jobs and other automation. Their tokens belong to the service principal, not to a person, so they keep working when people leave.`,
          comment: "Page description. The placeholder is the tenant name.",
        }),
      scope: (tenant: string) =>
        t({
          id: "service-principals.scope",
          message: `Tenant ${tenant}`,
          comment:
            "Chip naming the tenant an action applies to. The placeholder is the tenant name.",
        }),

      // Gates.
      noPermissionTitle: t({
        id: "service-principals.no-permission-title",
        message: "You need access to view service principals",
        comment: "Heading shown to someone who can't see service principals.",
      }),
      noPermissionDescription: t({
        id: "service-principals.no-permission-description",
        message:
          "Viewing them needs the service_principals:read permission, which the admin and auditor roles include.",
        comment:
          "Body of the no-access state, at most 140 characters. service_principals:read is a permission key and stays untranslated. Admin and auditor are role names.",
      }),
      needsWrite: t({
        id: "service-principals.needs-write",
        message:
          "Needs the service_principals:write permission, which the admin role includes.",
        comment:
          "Reason an action isn't available, shown next to the action. service_principals:write is a permission key and stays untranslated.",
      }),
      notAvailableTitle: t({
        id: "service-principals.not-available-title",
        message: "Service principals aren’t available",
        comment:
          "Heading when this deployment of kurra has no store for service principals.",
      }),
      notAvailableDescription: t({
        id: "service-principals.not-available-description",
        message:
          "This deployment doesn’t keep service principals. Personal tokens, created from your account, still work.",
        comment: "Body of the not available state.",
      }),

      // List.
      tableLabel: t({
        id: "service-principals.table-label",
        message: "Service principals",
        comment: "Accessible name of the table of service principals.",
      }),
      resultsHeading: t({
        id: "service-principals.results-heading",
        message: "Service principals in this tenant",
        comment: "Heading for screen readers above the table.",
      }),
      colName: t({
        id: "service-principals.col-name",
        message: "Name",
        comment: "Column header: the service principal's name.",
      }),
      colRole: t({
        id: "service-principals.col-role",
        message: "Role",
        comment:
          "Column header: the role that limits what the service principal's tokens can do.",
      }),
      colStatus: t({
        id: "service-principals.col-status",
        message: "Status",
        comment: "Column header: whether the service principal is active.",
      }),
      colCreated: t({
        id: "service-principals.col-created",
        message: "Created",
        comment: "Column header: when the service principal was created.",
      }),
      colActions: t({
        id: "service-principals.col-actions",
        message: "Actions",
        comment: "Column header of the row actions menu. Hidden visually.",
      }),
      statusActive: t({
        id: "service-principals.status-active",
        message: "Active",
        comment: "Status of a service principal whose tokens work.",
      }),
      statusOff: t({
        id: "service-principals.status-off",
        message: "Turned off",
        comment:
          "Status of a service principal whose tokens don't work until it is turned on again.",
      }),
      rowLabel: (name: string, status: string) =>
        t({
          id: "service-principals.row-label",
          message: `${name}, ${status}`,
          comment:
            "Accessible name of a table row. The placeholders are the service principal's name and its status.",
        }),
      emptyTitle: t({
        id: "service-principals.empty-title",
        message: "No service principals yet",
        comment: "Heading when the tenant has no service principals.",
      }),
      emptyDescription: t({
        id: "service-principals.empty-description",
        message:
          "A service principal gives a CI job or other automation its own tokens, which keep working when the person who set it up leaves.",
        comment: "Body of the first-use empty state.",
      }),
      emptyNoWrite: t({
        id: "service-principals.empty-no-write",
        message:
          "Service principals appear here once a tenant admin creates one.",
        comment:
          "Body of the empty state for someone who can't create service principals.",
      }),
      loadFailed: (reason: string) =>
        t({
          id: "service-principals.load-failed",
          message: `Couldn’t load service principals. ${reason}`,
          comment:
            "Error when the list failed to load. The placeholder is a sentence with the reason.",
        }),
      loadMore: t({
        id: "service-principals.load-more",
        message: "Load more",
        comment: "Button that loads the next page of the list.",
      }),

      // Actions.
      createAction: t({
        id: "service-principals.create-action",
        message: "Create service principal",
        comment: "Button that opens the dialog to create a service principal.",
      }),
      openDetails: t({
        id: "service-principals.open-details",
        message: "View details",
        comment:
          "Row menu item that opens the service principal's page with its tokens.",
      }),
      editAction: t({
        id: "service-principals.edit-action",
        message: "Edit",
        comment:
          "Menu item that changes a service principal's name, description or role.",
      }),
      turnOffAction: t({
        id: "service-principals.turn-off-action",
        message: "Turn off",
        comment:
          "Menu item that stops every token of the service principal from working until it is turned on again.",
      }),
      turnOnAction: t({
        id: "service-principals.turn-on-action",
        message: "Turn on",
        comment:
          "Menu item that lets the tokens of a turned off service principal work again.",
      }),
      deleteAction: t({
        id: "service-principals.delete-action",
        message: "Delete service principal",
        comment:
          "Menu item that deletes the service principal and revokes all of its tokens.",
      }),

      // Roles.
      roleDescription: (name: string, system: boolean, count: number | null) =>
        name === "publisher" && system
          ? t({
              id: "service-principals.role-publisher-help",
              message: "Its tokens can pull and publish packages.",
              comment:
                "Explains the Publisher role when it limits a service principal. Pull is what a package client does to install.",
            })
          : name === "reader" && system
            ? t({
                id: "service-principals.role-reader-help",
                message: "Its tokens can pull packages.",
                comment:
                  "Explains the Reader role when it limits a service principal. Pull is what a package client does to install.",
              })
            : count === null
              ? t({
                  id: "service-principals.role-custom-help",
                  message: "A custom role of registry permissions.",
                  comment:
                    "Explains a custom role in the role choice of a service principal.",
                })
              : t({
                  id: "service-principals.role-custom-count-help",
                  message: plural(count, {
                    one: "A custom role. Its tokens can hold its # registry permission.",
                    other:
                      "A custom role. Its tokens can hold up to # of its registry permissions.",
                  }),
                  comment:
                    "Explains a custom role in the role choice of a service principal. The number is how many registry permissions the role has.",
                }),
      roleNotHeldShort: t({
        id: "service-principals.role-not-held-short",
        message: "You don’t hold every permission of this role.",
        comment:
          "Reason a role can't be chosen for a service principal: the person doesn't hold all of its permissions.",
      }),

      // Create and edit.
      createTitle: t({
        id: "service-principals.create-title",
        message: "Create service principal",
        comment: "Title of the dialog that creates a service principal.",
      }),
      createDescription: t({
        id: "service-principals.create-description",
        message:
          "A machine identity that owns its own tokens. Its role is the most any of its tokens can do.",
        comment: "Description in the create service principal dialog.",
      }),
      createSubmit: t({
        id: "service-principals.create-submit",
        message: "Create service principal",
        comment: "Submit button of the create dialog.",
      }),
      editTitle: (name: string) =>
        t({
          id: "service-principals.edit-title",
          message: `Edit ${name}`,
          comment:
            "Title of the dialog that edits a service principal. The placeholder is its name.",
        }),
      editDescription: t({
        id: "service-principals.edit-description",
        message:
          "A new role limits the existing tokens from their next request.",
        comment: "Description in the edit service principal dialog.",
      }),
      editSubmit: t({
        id: "service-principals.edit-submit",
        message: "Save changes",
        comment: "Submit button of the edit dialog.",
      }),
      nameLabel: t({
        id: "service-principals.name-label",
        message: "Name",
        comment: "Label of the service principal's name field.",
      }),
      nameHelp: t({
        id: "service-principals.name-help",
        message: "Unique in this tenant, for example release pipeline.",
        comment:
          "Help under the name field. The example name can be translated.",
      }),
      nameRequired: t({
        id: "service-principals.name-required",
        message: "Enter a name.",
        comment: "Error when the name is empty.",
      }),
      nameTooLong: t({
        id: "service-principals.name-too-long",
        message: "Use 100 characters or fewer.",
        comment: "Error when the name is longer than 100 characters.",
      }),
      nameTaken: t({
        id: "service-principals.name-taken",
        message:
          "Another service principal in this tenant has this name. Choose another name.",
        comment: "Error when the server says the name is already used.",
      }),
      descriptionLabel: t({
        id: "service-principals.description-label",
        message: "Description",
        comment: "Label of the service principal's description field.",
      }),
      descriptionHelp: t({
        id: "service-principals.description-help",
        message: "What it’s for and who looks after it.",
        comment: "Help under the description field.",
      }),
      descriptionTooLong: t({
        id: "service-principals.description-too-long",
        message: "Use 1,000 characters or fewer.",
        comment: "Error when the description is too long.",
      }),
      roleLabel: t({
        id: "service-principals.role-label",
        message: "Role",
        comment:
          "Label of the role choice: the most any token of the service principal can do.",
      }),
      roleHelp: t({
        id: "service-principals.role-help",
        message:
          "The most any of its tokens can do. Only publisher, reader and custom roles of registry permissions can limit a service principal.",
        comment:
          "Help under the role choice. Publisher and reader are role names.",
      }),
      roleRequired: t({
        id: "service-principals.role-required",
        message: "Choose a role.",
        comment: "Error when no role was chosen.",
      }),
      roleNotAllowed: t({
        id: "service-principals.role-not-allowed",
        message:
          "This role can’t limit a service principal. Choose publisher, reader, or a custom role that holds only registry permissions.",
        comment:
          "Error when the server refuses a role for a service principal. Publisher and reader are role names.",
      }),
      roleNotHeld: t({
        id: "service-principals.role-not-held",
        message:
          "You can only choose a role whose permissions you hold yourself. Choose another role.",
        comment:
          "Error when the server refuses a role because it has permissions the person doesn't hold. The permission keys follow.",
      }),
      rolesLoading: t({
        id: "service-principals.roles-loading",
        message: "Loading roles",
        comment: "Shown while the roles that can be chosen load.",
      }),
      currentRole: (role: string) =>
        t({
          id: "service-principals.current-role",
          message: `Current role: ${role}.`,
          comment: "Help in the edit dialog. The placeholder is a role name.",
        }),
      created: (name: string) =>
        t({
          id: "service-principals.created",
          message: `Service principal ${name} created`,
          comment: "Confirmation after creating. The placeholder is the name.",
        }),
      saved: (name: string) =>
        t({
          id: "service-principals.saved",
          message: `Changes to ${name} saved`,
          comment: "Confirmation after editing. The placeholder is the name.",
        }),
      nothingChanged: t({
        id: "service-principals.nothing-changed",
        message: "Nothing has changed. Change a field, or cancel.",
        comment: "Error when the edit dialog is saved without any change.",
      }),
      createFailed: (reason: string) =>
        t({
          id: "service-principals.create-failed",
          message: `Couldn’t create the service principal. ${reason}`,
          comment:
            "Error in the create dialog. The placeholder is a sentence with the reason.",
        }),
      saveFailed: (reason: string) =>
        t({
          id: "service-principals.save-failed",
          message: `Couldn’t save the changes. ${reason}`,
          comment:
            "Error in the edit dialog. The placeholder is a sentence with the reason.",
        }),
      forbidden: t({
        id: "service-principals.forbidden",
        message:
          "Your role can’t manage service principals. A tenant admin can.",
        comment: "Error when the server refuses a change for lack of access.",
      }),
      gone: t({
        id: "service-principals.gone",
        message: "That service principal no longer exists.",
        comment: "Error when the service principal was deleted meanwhile.",
      }),

      // Turn off and on.
      turnOffTitle: (name: string) =>
        t({
          id: "service-principals.turn-off-title",
          message: `Turn off ${name}?`,
          comment:
            "Title of the confirmation for turning off a service principal. The placeholder is its name.",
        }),
      turnOffEffect: (name: string) =>
        t({
          id: "service-principals.turn-off-effect",
          message: `Every token of ${name} stops working until you turn it on again.`,
          comment:
            "What turning off does. The placeholder is the service principal's name.",
        }),
      turnOffKept: t({
        id: "service-principals.turn-off-kept",
        message: "Its tokens are kept, and work again when it’s turned on.",
        comment: "Consequence in the turn off confirmation.",
      }),
      turnOffClients: t({
        id: "service-principals.turn-off-clients",
        message:
          "CI jobs and clients that use its tokens are refused from their next request.",
        comment:
          "What clients see after the service principal is turned off or deleted.",
      }),
      turnOffConfirm: t({
        id: "service-principals.turn-off-confirm",
        message: "Turn off",
        comment: "Confirm button of the turn off dialog.",
      }),
      turnedOff: (name: string) =>
        t({
          id: "service-principals.turned-off",
          message: `Service principal ${name} turned off`,
          comment: "Confirmation after turning off. The placeholder is a name.",
        }),
      turnOffFailed: (reason: string) =>
        t({
          id: "service-principals.turn-off-failed",
          message: `Couldn’t turn off the service principal. ${reason}`,
          comment:
            "Error in the turn off dialog. The placeholder is a sentence with the reason.",
        }),
      turnOnTitle: (name: string) =>
        t({
          id: "service-principals.turn-on-title",
          message: `Turn on ${name}?`,
          comment:
            "Title of the confirmation for turning on a service principal. The placeholder is its name.",
        }),
      turnOnDescription: t({
        id: "service-principals.turn-on-description",
        message:
          "Its tokens that haven’t expired or been revoked work again at once.",
        comment: "Body of the turn on confirmation.",
      }),
      turnOnConfirm: t({
        id: "service-principals.turn-on-confirm",
        message: "Turn on",
        comment: "Confirm button of the turn on dialog.",
      }),
      cancel: t({
        id: "service-principals.cancel",
        message: "Cancel",
        comment: "Closes a dialog without changing anything.",
      }),
      turnedOn: (name: string) =>
        t({
          id: "service-principals.turned-on",
          message: `Service principal ${name} turned on`,
          comment: "Confirmation after turning on. The placeholder is a name.",
        }),
      turnOnFailed: (reason: string) =>
        t({
          id: "service-principals.turn-on-failed",
          message: `Couldn’t turn on the service principal. ${reason}`,
          comment:
            "Error in the turn on dialog. The placeholder is a sentence with the reason.",
        }),

      // Delete.
      deleteTitle: (name: string) =>
        t({
          id: "service-principals.delete-title",
          message: `Delete ${name}?`,
          comment:
            "Title of the delete confirmation. The placeholder is the service principal's name.",
        }),
      deleteEffect: (name: string) =>
        t({
          id: "service-principals.delete-effect",
          message: `Deleting ${name} permanently revokes all of its tokens. You can’t undo this.`,
          comment:
            "What deleting does. The placeholder is the service principal's name. Revoke means to permanently stop a token from working.",
        }),
      deleteTrust: t({
        id: "service-principals.delete-trust",
        message:
          "Workload identity trust policies that name it stop matching, so CI jobs can’t get tokens through them.",
        comment:
          "Consequence in the delete confirmation. A workload identity trust policy lets a CI job exchange its identity for a token of this service principal.",
      }),
      deleteName: t({
        id: "service-principals.delete-name",
        message: "Its name can be used again.",
        comment: "Consequence in the delete confirmation.",
      }),
      recordedInAudit: t({
        id: "service-principals.recorded-in-audit",
        message: "Recorded in the audit log.",
        comment: "Last consequence in a confirmation.",
      }),
      deleteConfirm: t({
        id: "service-principals.delete-confirm",
        message: "Delete service principal",
        comment: "Confirm button of the delete dialog.",
      }),
      deleted: (name: string) =>
        t({
          id: "service-principals.deleted",
          message: `Service principal ${name} deleted`,
          comment: "Confirmation after deleting. The placeholder is a name.",
        }),
      deleteFailed: (reason: string) =>
        t({
          id: "service-principals.delete-failed",
          message: `Couldn’t delete the service principal. ${reason}`,
          comment:
            "Error in the delete dialog. The placeholder is a sentence with the reason.",
        }),

      // Detail.
      backToList: t({
        id: "service-principals.back-to-list",
        message: "View service principals",
        comment:
          "Action that leaves a service principal's page for the list. At most 24 characters.",
      }),
      factRole: t({
        id: "service-principals.fact-role",
        message: "Role",
        comment: "Label in the service principal's facts.",
      }),
      factStatus: t({
        id: "service-principals.fact-status",
        message: "Status",
        comment: "Label in the service principal's facts.",
      }),
      factCreated: t({
        id: "service-principals.fact-created",
        message: "Created",
        comment: "Label in the service principal's facts.",
      }),
      factTurnedOff: t({
        id: "service-principals.fact-turned-off",
        message: "Turned off",
        comment:
          "Label in the service principal's facts: when it was turned off.",
      }),
      factId: t({
        id: "service-principals.fact-id",
        message: "ID",
        comment: "Label in the service principal's facts. ID means identifier.",
      }),
      copyId: t({
        id: "service-principals.copy-id",
        message: "Copy service principal ID",
        comment: "Accessible name of the button that copies the id.",
      }),
      factDescription: t({
        id: "service-principals.fact-description",
        message: "Description",
        comment: "Label in the service principal's facts.",
      }),
      noDescription: t({
        id: "service-principals.no-description",
        message: "None",
        comment: "Shown when the service principal has no description.",
      }),
      offNotice: t({
        id: "service-principals.off-notice",
        message:
          "This service principal is turned off. None of its tokens work until it’s turned on again.",
        comment: "Notice on the page of a turned off service principal.",
      }),
      notFoundTitle: t({
        id: "service-principals.not-found-title",
        message: "That service principal doesn’t exist",
        comment: "Heading when a link names a service principal that is gone.",
      }),
      notFoundDescription: t({
        id: "service-principals.not-found-description",
        message:
          "It may have been deleted, or it belongs to another tenant. Its tokens no longer work.",
        comment: "Body of the not found state.",
      }),
      detailLoadFailed: (reason: string) =>
        t({
          id: "service-principals.detail-load-failed",
          message: `Couldn’t load the service principal. ${reason}`,
          comment:
            "Error when one service principal failed to load. The placeholder is a sentence with the reason.",
        }),
      retry: t({
        id: "service-principals.retry",
        message: "Try again",
        comment: "Button that loads again after a failure.",
      }),
      loading: t({
        id: "service-principals.loading",
        message: "Loading service principal",
        comment: "Shown while one service principal loads.",
      }),

      // Tokens.
      tokensHeading: t({
        id: "service-principals.tokens-heading",
        message: "Tokens",
        comment: "Heading of the service principal's tokens.",
      }),
      tokensDescription: t({
        id: "service-principals.tokens-description",
        message:
          "Tokens this service principal owns. Each holds some of its role’s permissions, never more.",
        comment: "Description of the tokens section.",
      }),
      tokensTableLabel: (name: string) =>
        t({
          id: "service-principals.tokens-table-label",
          message: `Tokens of ${name}`,
          comment:
            "Accessible name of the tokens table. The placeholder is the service principal's name.",
        }),
      tokensEmptyTitle: t({
        id: "service-principals.tokens-empty-title",
        message: "No tokens yet",
        comment: "Heading when the service principal has no live tokens.",
      }),
      tokensEmptyDescription: t({
        id: "service-principals.tokens-empty-description",
        message:
          "Create a token for a CI job or another client, and store it as that job’s secret.",
        comment: "Body of the tokens empty state.",
      }),
      tokensEmptyNoWrite: t({
        id: "service-principals.tokens-empty-no-write",
        message: "Tokens appear here once a tenant admin creates one.",
        comment:
          "Body of the tokens empty state for someone who can't create tokens.",
      }),
      tokensLoadFailed: (reason: string) =>
        t({
          id: "service-principals.tokens-load-failed",
          message: `Couldn’t load the tokens. ${reason}`,
          comment:
            "Error when the tokens failed to load. The placeholder is a sentence with the reason.",
        }),
      createToken: t({
        id: "service-principals.create-token",
        message: "Create token",
        comment: "Button that opens the page that creates a token.",
      }),
      createTokenOff: t({
        id: "service-principals.create-token-off",
        message: "Turn on the service principal before creating a token.",
        comment:
          "Reason Create token isn't available while the service principal is turned off.",
      }),
      revokeEffect: (name: string) =>
        t({
          id: "service-principals.revoke-effect",
          message: `Revoking ${name} permanently stops it from working. You can’t undo this.`,
          comment:
            "What revoking a token does. The placeholder is the token's name.",
        }),

      // Create token page.
      mintTitle: (name: string) =>
        t({
          id: "service-principals.mint-title",
          message: `Create token for ${name}`,
          comment:
            "Heading of the page that creates a token for a service principal. The placeholder is its name.",
        }),
      mintDescription: t({
        id: "service-principals.mint-description",
        message:
          "Choose what this token can do and which registries it can reach. It can’t do more than the service principal’s role, or more than you can.",
        comment: "Description of the create token page.",
      }),
      mintNameHelp: t({
        id: "service-principals.mint-name-help",
        message:
          "A name that tells you where the token is used, such as release pipeline.",
        comment:
          "Help under the token name field. The example can be translated.",
      }),
      mintPermissionsHelp: t({
        id: "service-principals.mint-permissions-help",
        message:
          "Only registry permissions that the service principal’s role allows and that you hold yourself are listed.",
        comment: "Help above the permission list of the create token page.",
      }),
      mintNothingToGive: t({
        id: "service-principals.mint-nothing-to-give",
        message:
          "You hold none of the permissions this service principal’s role allows, so there’s nothing to give a token.",
        comment: "Shown instead of the permission list when nothing can be given.",
      }),
      mintRoleUnknown: t({
        id: "service-principals.mint-role-unknown",
        message:
          "The service principal’s role couldn’t be read, so the permissions are checked against it when you create the token.",
        comment:
          "Note when the role's permissions aren't known, so the list isn't limited to them.",
      }),
      outsideRoleTitle: t({
        id: "service-principals.outside-role-title",
        message: "Outside the service principal’s role",
        comment:
          "Title of the error when chosen permissions aren't allowed by the service principal's role.",
      }),
      outsideRole: (n: number) =>
        t({
          id: "service-principals.outside-role",
          message: plural(n, {
            one: "The service principal’s role doesn’t allow this permission. Remove it and try again.",
            other:
              "The service principal’s role doesn’t allow these permissions. Remove them and try again.",
          }),
          comment:
            "Error when chosen permissions aren't allowed by the service principal's role. The permission keys follow. The number is how many.",
        }),
      notRegistry: (n: number) =>
        t({
          id: "service-principals.not-registry",
          message: plural(n, {
            one: "A service principal’s token can only hold registry permissions. Remove this permission and try again.",
            other:
              "A service principal’s token can only hold registry permissions. Remove these permissions and try again.",
          }),
          comment:
            "Error when chosen permissions don't act on a registry. The permission keys follow. The number is how many.",
        }),
      mintOff: t({
        id: "service-principals.mint-off",
        message:
          "This service principal is turned off. Turn it on, then create the token.",
        comment:
          "Error when the server refuses a token because the service principal is turned off.",
      }),
      registryNotHeld: t({
        id: "service-principals.registry-not-held",
        message:
          "You can’t reach every registry yourself, so you can’t give a token all of them. Choose registries.",
        comment:
          "Error at the registries field when the person can't give access to every registry.",
      }),
      mintNoWriteTitle: t({
        id: "service-principals.mint-no-write-title",
        message: "You can’t create tokens for service principals",
        comment:
          "Title shown on the create token page to someone without the permission.",
      }),
      mintOffTitle: t({
        id: "service-principals.mint-off-title",
        message: "This service principal is turned off",
        comment:
          "Title shown on the create token page of a turned off service principal.",
      }),
      backToPrincipal: t({
        id: "service-principals.back-to-principal",
        message: "View service principal",
        comment:
          "Action that leaves the create token page for the service principal's page. At most 24 characters.",
      }),

      tokenCount: (n: number, more: boolean) =>
        more
          ? t({
              id: "service-principals.token-count-more",
              message: plural(n, {
                one: "More than # token",
                other: "More than # tokens",
              }),
              comment:
                "How many live tokens the service principal has, when more pages exist. The number is how many are loaded.",
            })
          : t({
              id: "service-principals.token-count",
              message: plural(n, {
                one: "# token",
                other: "# tokens",
              }),
              comment: "How many live tokens the service principal has.",
            }),
      factTokens: t({
        id: "service-principals.fact-tokens",
        message: "Tokens",
        comment: "Label in the facts: how many live tokens it has.",
      }),
      keyList: (keys: readonly string[]) => format.list(keys),
    }),
    [t, format],
  );
}

export type ServicePrincipalsMessages = ReturnType<
  typeof useServicePrincipalsMessages
>;

/** The display name of a role: publisher and reader by their system names, a custom role as it is. */
export function useRoleName() {
  const roles = useRolesMessages();
  return (name: string) =>
    roles.roleName({
      name,
      is_system: name === "publisher" || name === "reader",
    });
}
