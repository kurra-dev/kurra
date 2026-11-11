import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

/**
 * Copy of the single sign-on rules: a tenant's rules in its drawer, their dialogs, and the organization roles the config
 * file gives, shown in the connection drawer of Organization > Settings > Single sign-on. A rule (a binding in the API)
 * gives people whose identity provider attribute holds a value one role in one tenant.
 */
export function useSsoRulesMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      // Shared.
      ruleRow: (attribute: string, value: string, role: string) =>
        t({
          id: "org-settings.sso.rules.row",
          message: `${{ attribute }} contains ${{ value }} → ${{ role }}`,
          comment:
            "One rule, such as groups contains engineering → Publisher. The placeholders are the attribute, the value it must hold and the role it gives.",
        }),
      anyoneElseRow: (role: string) =>
        t({
          id: "org-settings.sso.rules.anyone-else-row",
          message: `Anyone else → ${{ role }}`,
          comment:
            "The catch-all rule of a tenant. The placeholder is the role it gives, or No access. 'Anyone else' must match its translation elsewhere.",
        }),
      noAccess: t({
        id: "org-settings.sso.rules.no-access",
        message: "No access",
        comment:
          "What Anyone else gets when the tenant has no catch-all rule: no account in the tenant.",
      }),
      retry: t({
        id: "org-settings.sso.rules.retry",
        message: "Try again",
        comment: "Button that loads the rules again.",
      }),
      connectionLabel: t({
        id: "org-settings.sso.rules.connection-label",
        message: "Connection",
        comment:
          "Label of the picker of the single sign-on connection whose rules are shown.",
      }),
      connectionName: (name: string) =>
        t({
          id: "org-settings.sso.rules.connection-name",
          message: `Connection: ${{ name }}`,
          comment:
            "Shown when the organization has one single sign-on connection. The placeholder is its name.",
        }),
      scope: (org: string) =>
        t({
          id: "org-settings.sso.rules.scope",
          message: `Organization: ${{ org }}`,
          comment:
            "Scope chip of the rule dialogs. The placeholder is the organization name.",
        }),
      loading: t({
        id: "org-settings.sso.rules.loading",
        message: "Loading rules",
        comment: "Accessible label of the spinner while the rules load.",
      }),
      loadFailed: t({
        id: "org-settings.sso.rules.load-failed",
        message: "Couldn't load the sign-in rules.",
        comment: "Error shown when the rules could not be read.",
      }),

      // A tenant's rules, in its drawer.
      tenantHeading: t({
        id: "org-settings.sso.rules.tenant-heading",
        message: "Single sign-on access",
        comment:
          "Heading of the section of a tenant's drawer that lists who gets which role in the tenant when signing in through single sign-on.",
      }),
      tenantExplain: (connection: string) =>
        t({
          id: "org-settings.sso.rules.tenant-explain",
          message: `People signing in through ${{ connection }} get the first role that matches, checked top to bottom.`,
          comment:
            "One-line explanation above a tenant's ordered rules. The placeholder is the connection name.",
        }),
      tenantList: (tenant: string) =>
        t({
          id: "org-settings.sso.rules.tenant-list",
          message: `Sign-in rules for ${{ tenant }}`,
          comment:
            "Accessible name of a tenant's ordered list of rules. The placeholder is the tenant name.",
        }),
      moveUp: (row: string) =>
        t({
          id: "org-settings.sso.rules.move-up",
          message: `Move ${{ row }} up`,
          comment:
            "Accessible name of the button that moves a rule one place earlier. The placeholder is the rule.",
        }),
      moveDown: (row: string) =>
        t({
          id: "org-settings.sso.rules.move-down",
          message: `Move ${{ row }} down`,
          comment:
            "Accessible name of the button that moves a rule one place later. The placeholder is the rule.",
        }),
      editLabel: (row: string) =>
        t({
          id: "org-settings.sso.rules.edit-label",
          message: `Edit ${{ row }}`,
          comment:
            "Accessible name of the button that edits a rule. The placeholder is the rule.",
        }),
      deleteLabel: (row: string) =>
        t({
          id: "org-settings.sso.rules.delete-label",
          message: `Delete ${{ row }}`,
          comment:
            "Accessible name of the button that deletes a rule. The placeholder is the rule.",
        }),
      editAnyoneLabel: t({
        id: "org-settings.sso.rules.edit-anyone-label",
        message: "Edit what anyone else gets",
        comment:
          "Accessible name of the button that sets or clears the catch-all rule of a tenant.",
      }),
      addRule: t({
        id: "org-settings.sso.rules.add",
        message: "Add a rule",
        comment: "Button that opens the dialog adding one rule to this tenant.",
      }),
      atLimit: t({
        id: "org-settings.sso.rules.at-limit",
        message: "This connection has reached its limit of rules.",
        comment: "Reason the add rule button is unavailable.",
      }),
      moved: t({
        id: "org-settings.sso.rules.moved",
        message: "Order saved. It applies at each person's next sign-in.",
        comment: "Confirmation after a rule is moved.",
      }),
      moveFailed: t({
        id: "org-settings.sso.rules.move-failed",
        message: "Couldn't change the order.",
        comment: "Error after moving a rule failed.",
      }),

      // Add and edit a rule.
      addTitle: (tenant: string) =>
        t({
          id: "org-settings.sso.rules.add-title",
          message: `Add a rule for ${{ tenant }}`,
          comment:
            "Title of the dialog adding one rule to a tenant. The placeholder is the tenant name.",
        }),
      addDescription: t({
        id: "org-settings.sso.rules.add-description",
        message:
          "People whose attribute holds the value get the role here, unless an earlier rule matches them. The rule goes last.",
        comment: "Description in the add rule dialog.",
      }),
      addSubmit: t({
        id: "org-settings.sso.rules.add-submit",
        message: "Add rule",
        comment: "Submit button of the add rule dialog.",
      }),
      added: t({
        id: "org-settings.sso.rules.added",
        message: "Rule added",
        comment: "Confirmation after a rule is added.",
      }),
      addFailed: t({
        id: "org-settings.sso.rules.add-failed",
        message: "Couldn't add the rule.",
        comment: "Error in the add rule dialog when the server refuses.",
      }),
      duplicate: t({
        id: "org-settings.sso.rules.duplicate",
        message: "This tenant already has a rule for that value.",
        comment:
          "Error when a tenant already has a rule for the same attribute and value.",
      }),
      attributeLabel: t({
        id: "org-settings.sso.rules.attribute-label",
        message: "Attribute",
        comment: "Label of the field naming the claim or attribute to read.",
      }),
      attributeHelp: t({
        id: "org-settings.sso.rules.attribute-help",
        message:
          "The name of the claim (OpenID Connect) or attribute (SAML) your provider sends, such as groups.",
        comment: "Help under the attribute field.",
      }),
      attributeRequired: t({
        id: "org-settings.sso.rules.attribute-required",
        message: "Enter the attribute name.",
        comment: "Error under the attribute field when empty.",
      }),
      valueLabel: t({
        id: "org-settings.sso.rules.value-label",
        message: "Value",
        comment: "Label of the field for the attribute value to match.",
      }),
      valueHelp: t({
        id: "org-settings.sso.rules.value-help",
        message:
          "Matches exactly, including capitals. If the attribute holds a list, any one entry can match.",
        comment: "Help under the value field.",
      }),
      valueRequired: t({
        id: "org-settings.sso.rules.value-required",
        message: "Enter the value to match.",
        comment: "Error under the value field when empty.",
      }),
      valueSpaces: t({
        id: "org-settings.sso.rules.value-spaces",
        message: "Remove the spaces at the start and end.",
        comment:
          "Error under the value field when it starts or ends with a space.",
      }),
      roleLabel: t({
        id: "org-settings.sso.rules.role-label",
        message: "Role",
        comment: "Label of the role field of a rule dialog.",
      }),
      editTitle: (tenant: string) =>
        t({
          id: "org-settings.sso.rules.edit-title",
          message: `Edit rule for ${{ tenant }}`,
          comment:
            "Title of the dialog editing one rule. The placeholder is the tenant name.",
        }),
      editDescription: t({
        id: "org-settings.sso.rules.edit-description",
        message:
          "A new role applies right away. A new attribute or value removes the access this rule gave right away; people get it back at their next sign-in if they still match.",
        comment: "Description in the edit rule dialog.",
      }),
      saveSubmit: t({
        id: "org-settings.sso.rules.save-submit",
        message: "Save changes",
        comment: "Submit button of the edit dialogs.",
      }),
      saved: t({
        id: "org-settings.sso.rules.saved",
        message: "Rule saved",
        comment: "Confirmation after a rule is changed.",
      }),
      saveFailed: t({
        id: "org-settings.sso.rules.save-failed",
        message: "Couldn't save the rule.",
        comment: "Error in the edit dialogs.",
      }),
      nothingChanged: t({
        id: "org-settings.sso.rules.nothing-changed",
        message: "Nothing has changed.",
        comment: "Shown when an edit dialog is saved without a change.",
      }),

      // Anyone else.
      anyoneTitle: (tenant: string) =>
        t({
          id: "org-settings.sso.rules.anyone-title",
          message: `Anyone else in ${{ tenant }}`,
          comment:
            "Title of the dialog that sets what everyone no rule matches gets in a tenant. The placeholder is the tenant name.",
        }),
      anyoneDescription: t({
        id: "org-settings.sso.rules.anyone-description",
        message:
          "Applies to people signing in through this connection whom no rule above matches. A change applies right away.",
        comment: "Description in the Anyone else dialog.",
      }),
      anyoneChoice: t({
        id: "org-settings.sso.rules.anyone-choice",
        message: "Anyone else gets",
        comment: "Label of the choice between no access and a role.",
      }),
      anyoneChoiceRole: t({
        id: "org-settings.sso.rules.anyone-choice-role",
        message: "A role",
        comment: "Option: everyone no rule matches gets a role in the tenant.",
      }),

      // Delete a rule.
      deleteTitle: t({
        id: "org-settings.sso.rules.delete-title",
        message: "Delete rule",
        comment: "Title of the dialog deleting one rule.",
      }),
      deleteEffect: (row: string, tenant: string) =>
        t({
          id: "org-settings.sso.rules.delete-effect",
          message: `This deletes ${{ row }} in ${{ tenant }}.`,
          comment:
            "Effect line of the delete rule dialog. The placeholders are the rule, such as groups contains engineering → Publisher, and the tenant.",
        }),
      deleteConsequence: t({
        id: "org-settings.sso.rules.delete-consequence",
        message:
          "The access it gave is removed right away. People another rule of the tenant matches get that one at their next sign-in. Access granted by hand stays.",
        comment: "Consequence listed in the delete rule dialog.",
      }),
      deleteConfirm: t({
        id: "org-settings.sso.rules.delete-confirm",
        message: "Delete rule",
        comment: "Confirm button of the delete rule dialog.",
      }),
      deleted: t({
        id: "org-settings.sso.rules.deleted",
        message: "Rule deleted",
        comment: "Confirmation after a rule is deleted.",
      }),
      deleteFailed: t({
        id: "org-settings.sso.rules.delete-failed",
        message: "Couldn't delete the rule.",
        comment: "Error in the delete rule dialog.",
      }),

      // The config file's organization roles, in the connection drawer.
      orgRolesHeading: t({
        id: "org-settings.sso.rules.org-roles-heading",
        message: "Organization roles (from the config file)",
        comment:
          "Heading of the read-only list of attribute values that give an organization role (owner, auditor or viewer), set in the server's config file.",
      }),
      orgRolesEmpty: t({
        id: "org-settings.sso.rules.org-roles-empty",
        message:
          "No organization roles are mapped; give one group owner in auth.mapping.org_roles.",
        comment:
          "Shown when the config file maps no attribute value to an organization role. auth.mapping.org_roles is a config file key and stays untranslated.",
      }),
      orgRolesLoading: t({
        id: "org-settings.sso.rules.org-roles-loading",
        message: "Loading organization roles",
        comment: "Accessible label of the spinner while the rules load.",
      }),
      orgRolesLoadFailed: t({
        id: "org-settings.sso.rules.org-roles-load-failed",
        message: "Couldn't load the organization roles.",
        comment:
          "Error shown when the organization role rules could not be read.",
      }),
    }),
    [t],
  );
}

export type SsoRulesMessages = ReturnType<typeof useSsoRulesMessages>;
