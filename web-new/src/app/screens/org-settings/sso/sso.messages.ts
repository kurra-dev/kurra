import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { DEFAULT_SCOPES, MAX_RULES, NAME_MAX } from "./sso-model";
import type { ConnectionProblem } from "./sso-model";

/** Copy of the Single sign-on section of Organization > Settings. */
export function useSsoMessages() {
  const { t } = useLingui();
  return useMemo(() => {
    const problems: Record<ConnectionProblem, string> = {
      "name-required": t({
        id: "org-settings.sso.problem-name-required",
        message: "Enter a name.",
        comment: "Error under the connection name field when it is empty.",
      }),
      "name-long": t({
        id: "org-settings.sso.problem-name-long",
        message: `Use ${{ max: NAME_MAX }} characters or fewer.`,
        comment:
          "Error under the connection name field. The number is the most characters allowed.",
      }),
      "issuer-required": t({
        id: "org-settings.sso.problem-issuer-required",
        message: "Enter the issuer URL.",
        comment:
          "Error under the OpenID Connect issuer URL field when it is empty.",
      }),
      "issuer-https": t({
        id: "org-settings.sso.problem-issuer-https",
        message: "Enter an https URL, such as https://login.example.com.",
        comment:
          "Error under the OpenID Connect issuer URL field when the value is not an https address.",
      }),
      "client-id-required": t({
        id: "org-settings.sso.problem-client-id-required",
        message: "Enter the client ID.",
        comment: "Error under the OpenID Connect client ID field when empty.",
      }),
      "secret-required": t({
        id: "org-settings.sso.problem-secret-required",
        message: "Enter the client secret.",
        comment:
          "Error under the OpenID Connect client secret field when empty.",
      }),
      "scopes-openid": t({
        id: "org-settings.sso.problem-scopes-openid",
        message: "Scopes must include openid.",
        comment:
          "Error under the OpenID Connect scopes field when the list lacks the required openid scope. openid is a protocol term and stays as written.",
      }),
      "sso-url-required": t({
        id: "org-settings.sso.problem-sso-url-required",
        message: "Enter the single sign-on URL.",
        comment: "Error under the SAML single sign-on URL field when empty.",
      }),
      "sso-url-https": t({
        id: "org-settings.sso.problem-sso-url-https",
        message: "Enter an https URL.",
        comment:
          "Error under the SAML single sign-on URL field when it is not an https address.",
      }),
      "entity-required": t({
        id: "org-settings.sso.problem-entity-required",
        message: "Enter the identity provider's entity ID.",
        comment: "Error under the SAML identity provider entity ID field.",
      }),
      "cert-required": t({
        id: "org-settings.sso.problem-cert-required",
        message: "Paste the signing certificate.",
        comment: "Error under the SAML signing certificate field when empty.",
      }),
      "default-tenant": t({
        id: "org-settings.sso.problem-default-tenant",
        message: "Choose a tenant.",
        comment: "Error under the default access tenant field.",
      }),
      "default-role": t({
        id: "org-settings.sso.problem-default-role",
        message: "Choose a role.",
        comment: "Error under the default access role field.",
      }),
    };
    return {
      problems,
      loading: t({
        id: "org-settings.sso.loading",
        message: "Loading single sign-on connections",
        comment: "Accessible label of the spinner while the connections load.",
      }),
      loadFailed: t({
        id: "org-settings.sso.load-failed",
        message: "Couldn't load the single sign-on connections.",
        comment: "Error shown when the connection list could not be read.",
      }),
      retry: t({
        id: "org-settings.sso.retry",
        message: "Try again",
        comment: "Button that loads the connections again.",
      }),
      readOnlyReason: t({
        id: "org-settings.sso.read-only-reason",
        message: "Only an organization owner can change single sign-on.",
        comment:
          "Reason shown on a control the person can see but not use. Single sign-on lets people sign in with their company identity provider.",
      }),
      introSecurity: t({
        id: "org-settings.sso.intro",
        message:
          "A connection lets people sign in with your identity provider. Mapping rules decide which tenants and roles each person gets, from what the provider says about them.",
        comment:
          "Short introduction at the top of the single sign-on section. A tenant is a team or business unit inside the organization.",
      }),
      loginNote: t({
        id: "org-settings.sso.login-note",
        message:
          "People start from the connection's sign-in link, shown on the connection. The sign-in page does not list single sign-on connections.",
        comment:
          "Note in the single sign-on section: there is no per-organization sign-in button, people use a link the administrator hands out.",
      }),
      tableLabel: t({
        id: "org-settings.sso.table-label",
        message: "Single sign-on connections",
        comment: "Accessible name of the table of connections.",
      }),
      colName: t({
        id: "org-settings.sso.col-name",
        message: "Name",
        comment: "Column heading: the connection's name.",
      }),
      colType: t({
        id: "org-settings.sso.col-type",
        message: "Type",
        comment:
          "Column heading: the protocol of the connection, OpenID Connect or SAML.",
      }),
      colStatus: t({
        id: "org-settings.sso.col-status",
        message: "Status",
        comment:
          "Column heading: whether the connection is active or disabled.",
      }),
      colCreated: t({
        id: "org-settings.sso.col-created",
        message: "Created",
        comment: "Column heading: when the connection was created.",
      }),
      typeOidc: t({
        id: "org-settings.sso.type-oidc",
        message: "OpenID Connect",
        comment: "Name of the OpenID Connect protocol, shown as a tag.",
      }),
      typeSaml: t({
        id: "org-settings.sso.type-saml",
        message: "SAML",
        comment: "Name of the SAML protocol, shown as a tag.",
      }),
      statusActive: t({
        id: "org-settings.sso.status-active",
        message: "Active",
        comment: "Status of a connection that lets people sign in.",
      }),
      statusDisabled: t({
        id: "org-settings.sso.status-disabled",
        message: "Disabled",
        comment: "Status of a connection that refuses every sign-in.",
      }),
      rowLabel: (name: string, type: string) =>
        t({
          id: "org-settings.sso.row-label",
          message: `${{ name }}, ${{ type }}`,
          comment:
            "Accessible name of a connection row: its name, then its protocol.",
        }),
      emptyTitle: t({
        id: "org-settings.sso.empty-title",
        message: "No single sign-on connections yet",
        comment: "Title of the empty state of the connection list.",
      }),
      emptyDescription: t({
        id: "org-settings.sso.empty-description",
        message:
          "Add your identity provider so people can sign in with their company account.",
        comment: "Description of the empty state of the connection list.",
      }),
      // Add and edit dialogs.
      scope: (organization: string) =>
        t({
          id: "org-settings.sso.scope",
          message: `Organization ${{ organization }}`,
          comment:
            "Chip naming the organization a connection belongs to. The placeholder is the organization name.",
        }),
      addTitleOidc: t({
        id: "org-settings.sso.add-title-oidc",
        message: "Add OpenID Connect connection",
        comment:
          "Title of the dialog that adds a connection that uses the OpenID Connect protocol.",
      }),
      addTitleSaml: t({
        id: "org-settings.sso.add-title-saml",
        message: "Add SAML connection",
        comment:
          "Title of the dialog that adds a connection that uses the SAML protocol.",
      }),
      addOidcAction: t({
        id: "org-settings.sso.add-oidc-action",
        message: "Add OpenID Connect",
        comment:
          "Button that opens the dialog to add a connection that uses OpenID Connect.",
      }),
      addSamlAction: t({
        id: "org-settings.sso.add-saml-action",
        message: "Add SAML",
        comment:
          "Button that opens the dialog to add a connection that uses SAML.",
      }),
      addDescription: t({
        id: "org-settings.sso.add-description",
        message:
          "Enter what your identity provider gave you. After saving, copy the sign-in URLs shown on the connection into the provider.",
        comment: "Description under the title of the add connection dialog.",
      }),
      addSubmit: t({
        id: "org-settings.sso.add-submit",
        message: "Add connection",
        comment: "Submit button of the add connection dialog.",
      }),
      added: (name: string) =>
        t({
          id: "org-settings.sso.added",
          message: `Added ${{ name }}`,
          comment:
            "Confirmation after a connection is added. The placeholder is its name.",
        }),
      addFailed: t({
        id: "org-settings.sso.add-failed",
        message: "Couldn't add the connection.",
        comment:
          "Error shown in the add connection dialog when the server refuses.",
      }),
      nameLabel: t({
        id: "org-settings.sso.name-label",
        message: "Name",
        comment: "Label of the connection name field.",
      }),
      nameHelp: t({
        id: "org-settings.sso.name-help",
        message:
          "What people and administrators call this connection, such as Okta.",
        comment:
          "Help under the connection name field. Okta is an example identity provider.",
      }),
      issuerLabel: t({
        id: "org-settings.sso.issuer-label",
        message: "Issuer URL",
        comment: "Label of the OpenID Connect issuer URL field.",
      }),
      issuerHelp: t({
        id: "org-settings.sso.issuer-help",
        message:
          "Where kurra reads the provider's sign-in endpoints from. Private addresses are refused.",
        comment: "Help under the OpenID Connect issuer URL field.",
      }),
      clientIdLabel: t({
        id: "org-settings.sso.client-id-label",
        message: "Client ID",
        comment: "Label of the OpenID Connect client ID field.",
      }),
      clientSecretLabel: t({
        id: "org-settings.sso.client-secret-label",
        message: "Client secret",
        comment: "Label of the OpenID Connect client secret field.",
      }),
      clientSecretHelp: t({
        id: "org-settings.sso.client-secret-help",
        message:
          "Stored encrypted and never shown again. To change it later, replace the secret.",
        comment: "Help under the client secret field.",
      }),
      scopesLabel: t({
        id: "org-settings.sso.scopes-label",
        message: "Scopes",
        comment: "Label of the OpenID Connect scopes field.",
      }),
      scopesHelp: t({
        id: "org-settings.sso.scopes-help",
        message: `Separate with spaces. Must include openid. A groups claim often needs the groups scope. Default: ${{ scopes: DEFAULT_SCOPES }}.`,
        comment:
          "Help under the OpenID Connect scopes field. The placeholder is the default list of scopes; scope names stay as written.",
      }),
      metadataLabel: t({
        id: "org-settings.sso.metadata-label",
        message: "Identity provider metadata (optional)",
        comment: "Label of the SAML metadata field.",
      }),
      metadataHelp: t({
        id: "org-settings.sso.metadata-help",
        message:
          "Paste the metadata XML to fill the fields below. A value you type yourself wins.",
        comment: "Help under the SAML metadata field.",
      }),
      samlUrlLabel: t({
        id: "org-settings.sso.saml-url-label",
        message: "Single sign-on URL",
        comment: "Label of the SAML identity provider sign-in URL field.",
      }),
      samlEntityLabel: t({
        id: "org-settings.sso.saml-entity-label",
        message: "Identity provider entity ID",
        comment: "Label of the SAML identity provider entity ID field.",
      }),
      samlCertLabel: t({
        id: "org-settings.sso.saml-cert-label",
        message: "Signing certificate",
        comment: "Label of the SAML signing certificate field.",
      }),
      samlCertHelp: t({
        id: "org-settings.sso.saml-cert-help",
        message:
          "The provider's signing certificate in PEM form, starting with BEGIN CERTIFICATE. An expired certificate is refused.",
        comment: "Help under the SAML signing certificate field.",
      }),
      samlSpEntityLabel: t({
        id: "org-settings.sso.saml-sp-entity-label",
        message: "Service provider entity ID (optional)",
        comment: "Label of the field for kurra's own SAML entity ID.",
      }),
      samlSpEntityHelp: t({
        id: "org-settings.sso.saml-sp-entity-help",
        message:
          "Leave empty to use the metadata URL shown on the connection after saving.",
        comment: "Help under the service provider entity ID field.",
      }),
      editTitle: (name: string) =>
        t({
          id: "org-settings.sso.edit-title",
          message: `Edit ${{ name }}`,
          comment:
            "Title of the dialog that edits a connection. The placeholder is its name.",
        }),
      editDescription: t({
        id: "org-settings.sso.edit-description",
        message:
          "Change the name or how kurra reaches the identity provider. The protocol cannot change.",
        comment: "Description under the title of the edit connection dialog.",
      }),
      editSubmit: t({
        id: "org-settings.sso.edit-submit",
        message: "Save changes",
        comment: "Submit button of the edit connection dialog.",
      }),
      edited: (name: string) =>
        t({
          id: "org-settings.sso.edited",
          message: `Saved ${{ name }}`,
          comment:
            "Confirmation after a connection is edited. The placeholder is its name.",
        }),
      editFailed: t({
        id: "org-settings.sso.edit-failed",
        message: "Couldn't save the connection.",
        comment:
          "Error shown in the edit connection dialog when the server refuses.",
      }),
      editNothing: t({
        id: "org-settings.sso.edit-nothing",
        message: "Change something first.",
        comment:
          "Error shown when the edit dialog is submitted without a change.",
      }),
      gone: t({
        id: "org-settings.sso.gone",
        message: "This connection no longer exists.",
        comment:
          "Reason shown when a connection was removed while it was open.",
      }),
      defaultTitle: (name: string) =>
        t({
          id: "org-settings.sso.default-title",
          message: `Default access of ${{ name }}`,
          comment:
            "Title of the dialog that sets the access a sign-in gets when no mapping rule matches. The placeholder is the connection name.",
        }),
      defaultDescription: t({
        id: "org-settings.sso.default-description",
        message:
          "Choose whether a person no rule matches is refused, or gets one tenant and role.",
        comment: "Description in the default access dialog.",
      }),
      defaultSaved: (name: string) =>
        t({
          id: "org-settings.sso.default-saved",
          message: `Saved the default access of ${{ name }}`,
          comment:
            "Confirmation after the default access is saved. The placeholder is the connection name.",
        }),
      defaultHeading: t({
        id: "org-settings.sso.default-heading",
        message: "When no rule matches",
        comment:
          "Heading of the part of the edit dialog that sets the access a sign-in gets when none of the mapping rules matches.",
      }),
      defaultGrantLabel: t({
        id: "org-settings.sso.default-grant-label",
        message: "Default access",
        comment: "Label of the choice between refusing and granting a default.",
      }),
      defaultNone: t({
        id: "org-settings.sso.default-none",
        message: "No access",
        comment:
          "Option: a sign-in that no rule matches is refused. This is the safe default.",
      }),
      defaultSome: t({
        id: "org-settings.sso.default-some",
        message: "Give access",
        comment:
          "Option: a sign-in that no rule matches gets one tenant and role.",
      }),
      defaultHelp: t({
        id: "org-settings.sso.default-help",
        message:
          "Used only when no rule matches. It never adds to what rules grant.",
        comment: "Help under the default access choice.",
      }),
      defaultTenantLabel: t({
        id: "org-settings.sso.default-tenant-label",
        message: "Tenant",
        comment: "Label of the tenant field of the default access.",
      }),
      defaultRoleLabel: t({
        id: "org-settings.sso.default-role-label",
        message: "Role",
        comment: "Label of the role field of the default access.",
      }),
      // Replace secret.
      secretTitle: (name: string) =>
        t({
          id: "org-settings.sso.secret-title",
          message: `Replace the client secret of ${{ name }}`,
          comment:
            "Title of the dialog that replaces a connection's client secret. The placeholder is its name.",
        }),
      secretDescription: t({
        id: "org-settings.sso.secret-description",
        message:
          "The new secret takes effect at once. Create it at your identity provider first, then paste it here.",
        comment: "Description of the replace client secret dialog.",
      }),
      secretSubmit: t({
        id: "org-settings.sso.secret-submit",
        message: "Replace secret",
        comment: "Submit button of the replace client secret dialog.",
      }),
      secretNewLabel: t({
        id: "org-settings.sso.secret-new-label",
        message: "New client secret",
        comment: "Label of the field for the new client secret.",
      }),
      secretReplaced: (name: string) =>
        t({
          id: "org-settings.sso.secret-replaced",
          message: `Replaced the client secret of ${{ name }}`,
          comment:
            "Confirmation after the client secret is replaced. The placeholder is the connection name.",
        }),
      secretFailed: t({
        id: "org-settings.sso.secret-failed",
        message: "Couldn't replace the secret.",
        comment: "Error shown in the replace client secret dialog.",
      }),
      secretAudit: t({
        id: "org-settings.sso.secret-audit",
        message:
          "The change is recorded in the audit trail without the secret.",
        comment: "Note in the replace client secret dialog.",
      }),
      // Delete.
      deleteTitle: (name: string) =>
        t({
          id: "org-settings.sso.delete-title",
          message: `Delete ${{ name }}`,
          comment:
            "Title of the dialog that deletes a connection. The placeholder is its name.",
        }),
      deleteConfirm: t({
        id: "org-settings.sso.delete-confirm",
        message: "Delete connection",
        comment: "Confirm button of the delete connection dialog.",
      }),
      deleteConsequenceSignIn: t({
        id: "org-settings.sso.delete-consequence-sign-in",
        message:
          "Nobody can sign in through it any more, and its sign-in link stops working.",
        comment: "First consequence listed in the delete connection dialog.",
      }),
      deleteConsequenceRules: t({
        id: "org-settings.sso.delete-consequence-rules",
        message: "Its mapping rules are deleted with it.",
        comment: "Consequence listed in the delete connection dialog.",
      }),
      deleteConsequenceAccess: t({
        id: "org-settings.sso.delete-consequence-access",
        message:
          "People it already gave access to keep that access. It then counts as granted by hand and is no longer removed when a group changes.",
        comment:
          "Consequence listed in the delete connection dialog: memberships the connection created stay.",
      }),
      deleteConsequenceAudit: t({
        id: "org-settings.sso.delete-consequence-audit",
        message: "The deletion is recorded in the audit trail.",
        comment: "Consequence listed in the delete connection dialog.",
      }),
      deleteClientImpact: t({
        id: "org-settings.sso.delete-client-impact",
        message:
          "Existing sessions are not ended. Remove a person from the organization to end theirs.",
        comment: "Note about sessions in the delete connection dialog.",
      }),
      deleted: (name: string) =>
        t({
          id: "org-settings.sso.deleted",
          message: `Deleted ${{ name }}`,
          comment:
            "Confirmation after a connection is deleted. The placeholder is its name.",
        }),
      deleteFailed: (name: string) =>
        t({
          id: "org-settings.sso.delete-failed",
          message: `Couldn't delete ${{ name }}.`,
          comment:
            "Error in the delete connection dialog. The placeholder is the connection name.",
        }),
      // Drawer.
      drawerDescription: t({
        id: "org-settings.sso.drawer-description",
        message:
          "How this connection reaches your identity provider, the values to enter there, and which tenants and roles people get.",
        comment: "Description under the title of the connection inspector.",
      }),
      factType: t({
        id: "org-settings.sso.fact-type",
        message: "Protocol",
        comment: "Fact label in the connection inspector.",
      }),
      factStatus: t({
        id: "org-settings.sso.fact-status",
        message: "Status",
        comment: "Fact label in the connection inspector.",
      }),
      factIssuer: t({
        id: "org-settings.sso.fact-issuer",
        message: "Issuer",
        comment: "Fact label: the OpenID Connect issuer URL.",
      }),
      factClientId: t({
        id: "org-settings.sso.fact-client-id",
        message: "Client ID",
        comment: "Fact label: the OpenID Connect client ID.",
      }),
      factScopes: t({
        id: "org-settings.sso.fact-scopes",
        message: "Scopes",
        comment: "Fact label: the OpenID Connect scopes requested.",
      }),
      factSecret: t({
        id: "org-settings.sso.fact-secret",
        message: "Client secret",
        comment: "Fact label: the OpenID Connect client secret.",
      }),
      secretStored: t({
        id: "org-settings.sso.secret-stored",
        message: "Stored, never shown",
        comment: "Value shown for a client secret that is saved.",
      }),
      secretMissing: t({
        id: "org-settings.sso.secret-missing",
        message: "Not set",
        comment: "Value shown when the connection has no client secret.",
      }),
      factSamlUrl: t({
        id: "org-settings.sso.fact-saml-url",
        message: "Provider sign-in URL",
        comment: "Fact label: the SAML identity provider's sign-in URL.",
      }),
      factSamlEntity: t({
        id: "org-settings.sso.fact-saml-entity",
        message: "Provider entity ID",
        comment: "Fact label: the SAML identity provider's entity ID.",
      }),
      factCert: t({
        id: "org-settings.sso.fact-cert",
        message: "Signing certificate",
        comment: "Fact label: the SAML signing certificate.",
      }),
      certValid: (days: number) =>
        t({
          id: "org-settings.sso.cert-valid",
          message: `Expires in ${{ days }} days`,
          comment:
            "Value of the signing certificate fact. The placeholder is the number of days left.",
        }),
      certExpired: t({
        id: "org-settings.sso.cert-expired",
        message: "Expired. Sign-ins fail until it is replaced.",
        comment: "Value of the signing certificate fact once it has expired.",
      }),
      factCreated: t({
        id: "org-settings.sso.fact-created",
        message: "Created",
        comment: "Fact label: when the connection was created.",
      }),
      factId: t({
        id: "org-settings.sso.fact-id",
        message: "Connection ID",
        comment: "Fact label: the connection's identifier.",
      }),
      copyId: t({
        id: "org-settings.sso.copy-id",
        message: "Copy the connection ID",
        comment: "Accessible name of the copy button of the connection ID.",
      }),
      providerHeading: t({
        id: "org-settings.sso.provider-heading",
        message: "Enter these at your identity provider",
        comment:
          "Heading of the part of the inspector that lists the URLs to configure at the identity provider.",
      }),
      providerHelp: t({
        id: "org-settings.sso.provider-help",
        message:
          "Copy each value into the matching field of the application you created for kurra.",
        comment: "Help under the identity provider values heading.",
      }),
      urlLogin: t({
        id: "org-settings.sso.url-login",
        message: "Sign-in link",
        comment:
          "Label of the address people open to start signing in through this connection.",
      }),
      urlCallback: t({
        id: "org-settings.sso.url-callback",
        message: "Redirect URI",
        comment: "Label of the OpenID Connect redirect address (callback URL).",
      }),
      urlAcs: t({
        id: "org-settings.sso.url-acs",
        message: "Assertion consumer service URL",
        comment: "Label of the SAML assertion consumer service (ACS) address.",
      }),
      urlSpEntity: t({
        id: "org-settings.sso.url-sp-entity",
        message: "Service provider entity ID",
        comment: "Label of kurra's own SAML entity ID.",
      }),
      urlMetadata: t({
        id: "org-settings.sso.url-metadata",
        message: "Service provider metadata URL",
        comment: "Label of the address of kurra's SAML metadata document.",
      }),
      copyValue: (label: string) =>
        t({
          id: "org-settings.sso.copy-value",
          message: `Copy ${{ label }}`,
          comment:
            "Accessible name of a copy button. The placeholder is the label of the value.",
        }),
      editAction: t({
        id: "org-settings.sso.edit-action",
        message: "Edit",
        comment:
          "Button in the connection inspector that opens the edit dialog.",
      }),
      secretAction: t({
        id: "org-settings.sso.secret-action",
        message: "Replace secret",
        comment:
          "Button in the connection inspector that opens the replace client secret dialog.",
      }),
      disableAction: t({
        id: "org-settings.sso.disable-action",
        message: "Disable",
        comment: "Button that stops a connection from accepting sign-ins.",
      }),
      enableAction: t({
        id: "org-settings.sso.enable-action",
        message: "Enable",
        comment:
          "Button that lets a disabled connection accept sign-ins again.",
      }),
      disabledToast: (name: string) =>
        t({
          id: "org-settings.sso.disabled-toast",
          message: `Disabled ${{ name }}`,
          comment: "Confirmation after a connection is disabled.",
        }),
      enabledToast: (name: string) =>
        t({
          id: "org-settings.sso.enabled-toast",
          message: `Enabled ${{ name }}`,
          comment: "Confirmation after a connection is enabled.",
        }),
      toggleFailed: t({
        id: "org-settings.sso.toggle-failed",
        message: "Couldn't change the status.",
        comment: "Error shown when enabling or disabling a connection fails.",
      }),
      deleteAction: t({
        id: "org-settings.sso.delete-action",
        message: "Delete",
        comment:
          "Button in the connection inspector that opens the delete dialog.",
      }),
      disabledBanner: t({
        id: "org-settings.sso.disabled-banner",
        message:
          "This connection is disabled. Every sign-in through it is refused.",
        comment: "Banner in the inspector of a disabled connection.",
      }),
      // Mapping editor.
      mapHeading: t({
        id: "org-settings.sso.map-heading",
        message: "Who gets what",
        comment:
          "Heading of the mapping editor: which tenants and roles people get from what the identity provider says about them.",
      }),
      mapIntro: t({
        id: "org-settings.sso.map-intro",
        message:
          "Each rule reads one claim or attribute the provider sends, such as groups. A person with a matching value gets every tenant and role listed for it. A value can grant several tenants. When several values match, the person gets all of them, and where two roles meet in one tenant the one with more permissions wins.",
        comment:
          "Explanation at the top of the mapping editor. A claim or attribute is a named piece of information in the sign-in response. A tenant is a team or business unit inside the organization.",
      }),
      mapSignIn: t({
        id: "org-settings.sso.map-sign-in",
        message:
          "Access is rechecked at every sign-in: when a person leaves a group, what a rule gave them is removed at their next sign-in. Access you granted by hand is never changed.",
        comment:
          "Note in the mapping editor about what happens at later sign-ins.",
      }),
      mapDefaultLabel: t({
        id: "org-settings.sso.map-default-label",
        message: "When no rule matches",
        comment: "Label of the line that shows the default access.",
      }),
      mapDefaultNone: t({
        id: "org-settings.sso.map-default-none",
        message: "The person is refused. They cannot sign in.",
        comment: "Shown when the connection has no default access.",
      }),
      mapDefaultSome: (grant: string) =>
        t({
          id: "org-settings.sso.map-default-some",
          message: `The person gets ${{ grant }}.`,
          comment:
            "Shown when the connection has a default access. The placeholder names the role and the tenant, such as Reader in Platform.",
        }),
      mapChangeDefault: t({
        id: "org-settings.sso.map-change-default",
        message: "Change default",
        comment:
          "Button that opens the edit dialog to change the default access.",
      }),
      mapAdd: t({
        id: "org-settings.sso.map-add",
        message: "Add mapping",
        comment:
          "Button that opens the dialog to map an attribute value to tenants and roles.",
      }),
      mapLoading: t({
        id: "org-settings.sso.map-loading",
        message: "Loading mapping rules",
        comment: "Accessible label of the spinner while rules load.",
      }),
      mapLoadFailed: t({
        id: "org-settings.sso.map-load-failed",
        message: "Couldn't load the mapping rules.",
        comment: "Error shown when the rules could not be read.",
      }),
      mapEmpty: t({
        id: "org-settings.sso.map-empty",
        message: "No mapping rules yet. Add one to give people access.",
        comment: "Shown when the connection has no rules.",
      }),
      mapListLabel: t({
        id: "org-settings.sso.map-list-label",
        message: "Mapping rules",
        comment: "Accessible name of the list of rules.",
      }),
      mapRuleCount: (count: number) =>
        t({
          id: "org-settings.sso.map-rule-count",
          message: `${{ count }} of ${{ max: MAX_RULES }} rules used`,
          comment:
            "Shows how many mapping rules the connection has, out of the most allowed.",
        }),
      mapValueLabel: (attribute: string, value: string) =>
        t({
          id: "org-settings.sso.map-value-label",
          message: `${{ attribute }} is ${{ value }}`,
          comment:
            "Names one group of rules: the attribute and the value it must hold, such as groups is engineering.",
        }),
      mapGrant: (role: string, tenant: string) =>
        t({
          id: "org-settings.sso.map-grant",
          message: `${{ role }} in ${{ tenant }}`,
          comment:
            "One tenant and role a rule grants, such as Publisher in Platform. The placeholders are the role and the tenant.",
        }),
      mapRemoveGrant: (grant: string) =>
        t({
          id: "org-settings.sso.map-remove-grant",
          message: `Remove ${{ grant }}`,
          comment:
            "Accessible name of the button that removes one granted tenant and role from a value. The placeholder is the grant, such as Publisher in Platform.",
        }),
      mapAddTenant: t({
        id: "org-settings.sso.map-add-tenant",
        message: "Add tenant",
        comment:
          "Button that adds another tenant and role to an existing value.",
      }),
      mapAtLimit: t({
        id: "org-settings.sso.map-at-limit",
        message: "This connection has reached its limit of rules.",
        comment: "Reason the add mapping button is unavailable.",
      }),
      // Mapping dialog.
      mapDialogTitle: t({
        id: "org-settings.sso.map-dialog-title",
        message: "Add mapping",
        comment:
          "Title of the dialog that maps an attribute value to tenants and roles.",
      }),
      mapDialogDescription: t({
        id: "org-settings.sso.map-dialog-description",
        message:
          "People whose attribute holds this exact value get every tenant and role listed. You can only give roles whose permissions you hold yourself.",
        comment: "Description in the add mapping dialog.",
      }),
      mapDialogSubmit: t({
        id: "org-settings.sso.map-dialog-submit",
        message: "Add mapping",
        comment: "Submit button of the add mapping dialog.",
      }),
      mapAdded: (value: string) =>
        t({
          id: "org-settings.sso.map-added",
          message: `Mapped ${{ value }}`,
          comment:
            "Confirmation after a mapping is added. The placeholder is the attribute value.",
        }),
      mapFailed: t({
        id: "org-settings.sso.map-failed",
        message: "Couldn't add the mapping.",
        comment:
          "Error shown in the add mapping dialog when the server refuses.",
      }),
      mapDuplicate: t({
        id: "org-settings.sso.map-duplicate",
        message:
          "A rule for this attribute, value and tenant already exists. Remove it first to change its role.",
        comment:
          "Error when a rule for the same attribute, value and tenant exists.",
      }),
      mapEscalation: t({
        id: "org-settings.sso.map-escalation",
        message:
          "You can't give a role with permissions you don't hold yourself. Pick a role you hold, or ask an owner.",
        comment:
          "Error when the person tries to map a role more powerful than their own.",
      }),
      mapAttributeLabel: t({
        id: "org-settings.sso.map-attribute-label",
        message: "Attribute",
        comment: "Label of the field naming the claim or attribute to read.",
      }),
      mapAttributeHelp: t({
        id: "org-settings.sso.map-attribute-help",
        message:
          "The name of the claim (OpenID Connect) or attribute (SAML) your provider sends, such as groups.",
        comment: "Help under the attribute field.",
      }),
      mapAttributeRequired: t({
        id: "org-settings.sso.map-attribute-required",
        message: "Enter the attribute name.",
        comment: "Error under the attribute field when empty.",
      }),
      mapValueLabel2: t({
        id: "org-settings.sso.map-value-field-label",
        message: "Value",
        comment: "Label of the field for the attribute value to match.",
      }),
      mapValueHelp: t({
        id: "org-settings.sso.map-value-help",
        message:
          "Matches exactly, including capitals. If the attribute holds a list, any one entry can match.",
        comment: "Help under the value field.",
      }),
      mapValueRequired: t({
        id: "org-settings.sso.map-value-required",
        message: "Enter the value to match.",
        comment: "Error under the value field when empty.",
      }),
      mapValueSpaces: t({
        id: "org-settings.sso.map-value-spaces",
        message: "Remove the spaces at the start and end.",
        comment:
          "Error under the value field when it starts or ends with a space.",
      }),
      mapTargetsLabel: t({
        id: "org-settings.sso.map-targets-label",
        message: "Gives",
        comment: "Label of the list of tenant and role pairs a value grants.",
      }),
      mapTenantLabel: (n: number) =>
        t({
          id: "org-settings.sso.map-tenant-label",
          message: `Tenant ${{ n }}`,
          comment:
            "Label of the tenant field of one pair in the add mapping dialog. The placeholder is its position, starting at 1.",
        }),
      mapRoleLabel: (n: number) =>
        t({
          id: "org-settings.sso.map-role-label",
          message: `Role ${{ n }}`,
          comment:
            "Label of the role field of one pair in the add mapping dialog. The placeholder is its position, starting at 1.",
        }),
      mapTenantRequired: t({
        id: "org-settings.sso.map-tenant-required",
        message: "Choose a tenant.",
        comment: "Error under a tenant field when none is chosen.",
      }),
      mapTenantTwice: t({
        id: "org-settings.sso.map-tenant-twice",
        message: "Each tenant can appear once. Use one role per tenant.",
        comment: "Error when the same tenant is chosen twice for one value.",
      }),
      mapRemovePair: (n: number) =>
        t({
          id: "org-settings.sso.map-remove-pair",
          message: `Remove pair ${{ n }}`,
          comment:
            "Accessible name of the button that removes one tenant and role pair from the add mapping dialog.",
        }),
      mapRemoveShort: t({
        id: "org-settings.sso.map-remove-short",
        message: "Remove",
        comment:
          "Button that removes one tenant and role pair from the add mapping dialog.",
      }),
      mapPairsLimit: t({
        id: "org-settings.sso.map-pairs-limit",
        message: "Save these first, then add more tenants to the value.",
        comment:
          "Reason the add another tenant button is unavailable: a dialog holds three tenants at once.",
      }),
      mapAddPair: t({
        id: "org-settings.sso.map-add-pair",
        message: "Add another tenant",
        comment:
          "Button in the add mapping dialog that adds one more tenant and role.",
      }),
      mapTenantsUnknown: t({
        id: "org-settings.sso.map-tenants-unknown",
        message:
          "You can't list the organization's tenants, so rules can't be added here.",
        comment:
          "Shown in the add mapping dialog when the tenant list cannot be read.",
      }),
      mapTenantsLoading: t({
        id: "org-settings.sso.map-tenants-loading",
        message: "Loading tenants",
        comment: "Accessible label while the tenant list loads.",
      }),
      mapRolesNote: t({
        id: "org-settings.sso.map-roles-note",
        message:
          "Custom roles belong to one tenant, so the roles offered follow the tenant you pick.",
        comment:
          "Note under the tenant and role pairs in the add mapping dialog.",
      }),
      mapRoleChooseTenant: t({
        id: "org-settings.sso.map-role-choose-tenant",
        message: "Choose a tenant first",
        comment: "Placeholder of a role field while no tenant is chosen.",
      }),
      mapTenantPlaceholder: t({
        id: "org-settings.sso.map-tenant-placeholder",
        message: "Choose a tenant",
        comment: "Placeholder of a tenant picker.",
      }),
      // Unmap.
      unmapTitle: t({
        id: "org-settings.sso.unmap-title",
        message: "Remove mapping",
        comment:
          "Title of the dialog that removes one tenant and role from a value.",
      }),
      unmapEffect: (grant: string, attribute: string, value: string) =>
        t({
          id: "org-settings.sso.unmap-effect",
          message: `${{ attribute }} is ${{ value }} will no longer give ${{ grant }}.`,
          comment:
            "Effect line of the remove mapping dialog. The placeholders are the attribute, the value and the grant, such as Publisher in Platform.",
        }),
      unmapConsequence: t({
        id: "org-settings.sso.unmap-consequence",
        message:
          "People already given this access lose it at their next sign-in, unless another rule still grants it. Access you gave by hand stays.",
        comment: "Consequence listed in the remove mapping dialog.",
      }),
      unmapConfirm: t({
        id: "org-settings.sso.unmap-confirm",
        message: "Remove mapping",
        comment: "Confirm button of the remove mapping dialog.",
      }),
      unmapped: t({
        id: "org-settings.sso.unmapped",
        message: "Mapping removed",
        comment: "Confirmation after a mapping is removed.",
      }),
      unmapFailed: t({
        id: "org-settings.sso.unmap-failed",
        message: "Couldn't remove the mapping.",
        comment: "Error in the remove mapping dialog.",
      }),
      // Evaluator.
      evalHeading: t({
        id: "org-settings.sso.eval-heading",
        message: "What would this person get?",
        comment:
          "Heading of the tester that shows the access a sample sign-in would get.",
      }),
      evalHelp: t({
        id: "org-settings.sso.eval-help",
        message:
          "Describe a sign-in, one name=value per line. Repeat a name to give it several values, as a list claim does. Nothing is changed.",
        comment: "Help above the sample sign-in field.",
      }),
      evalLabel: t({
        id: "org-settings.sso.eval-label",
        message: "Claims and attributes",
        comment: "Label of the field where a sample sign-in is typed.",
      }),
      evalPlaceholder: t({
        id: "org-settings.sso.eval-placeholder",
        message: "groups=engineering\ngroups=on-call",
        comment:
          "Example lines shown inside the sample sign-in field: names and values, kept as written.",
      }),
      evalSubmit: t({
        id: "org-settings.sso.eval-submit",
        message: "Check access",
        comment: "Button that evaluates the sample sign-in.",
      }),
      evalBadLines: (lines: string) =>
        t({
          id: "org-settings.sso.eval-bad-lines",
          message: `Use name=value on every line. Check line ${{ lines }}.`,
          comment:
            "Error under the sample sign-in field. The placeholder lists the line numbers to fix.",
        }),
      evalFailed: t({
        id: "org-settings.sso.eval-failed",
        message: "Couldn't check the access.",
        comment: "Error shown when the preview request fails.",
      }),
      evalResultLabel: t({
        id: "org-settings.sso.eval-result-label",
        message: "Result",
        comment: "Accessible name of the result of the access check.",
      }),
      evalNoAccess: t({
        id: "org-settings.sso.eval-no-access",
        message:
          "No access. This person would be refused: no rule matches and there is no default access.",
        comment:
          "Result when the sample sign-in matches nothing and there is no default.",
      }),
      evalHasAccess: (count: number) =>
        t({
          id: "org-settings.sso.eval-has-access",
          message: `This person would get ${{ count }} tenant and role pairs.`,
          comment:
            "Result when the sample sign-in gets access. The placeholder is how many tenant and role pairs.",
        }),
      evalUsedDefault: t({
        id: "org-settings.sso.eval-used-default",
        message: "No rule matched, so the default access applies.",
        comment: "Note in the result when the default access was used.",
      }),
      evalFromRule: t({
        id: "org-settings.sso.eval-from-rule",
        message: "From a rule",
        comment: "Tag on a granted pair that came from a mapping rule.",
      }),
      evalFromDefault: t({
        id: "org-settings.sso.eval-from-default",
        message: "Default",
        comment: "Tag on a granted pair that came from the default access.",
      }),
      evalSkipped: (grant: string, reason: string) =>
        t({
          id: "org-settings.sso.eval-skipped",
          message: `${{ grant }} would be skipped: ${{ reason }}`,
          comment:
            "Warning in the result about a pair that cannot be applied. The placeholders are the grant and the reason.",
        }),
      evalSkipTenant: t({
        id: "org-settings.sso.eval-skip-tenant",
        message: "the tenant no longer exists",
        comment: "Reason a pair would be skipped, after 'would be skipped:'.",
      }),
      evalSkipRole: t({
        id: "org-settings.sso.eval-skip-role",
        message: "the role no longer exists",
        comment: "Reason a pair would be skipped, after 'would be skipped:'.",
      }),
      evalSeats: t({
        id: "org-settings.sso.eval-seats",
        message:
          "The member limit is not checked here. A new person at the limit is refused.",
        comment:
          "Note under the result: the seat limit is not part of the preview.",
      }),
      // Misc.
      unknownTenant: t({
        id: "org-settings.sso.unknown-tenant",
        message: "Unknown tenant",
        comment: "Shown where a tenant's name could not be found.",
      }),
      createdBy: t({
        id: "org-settings.sso.created-by",
        message: "Created by",
        comment: "Fact label: who created the connection.",
      }),
    };
  }, [t]);
}

export type SsoMessages = ReturnType<typeof useSsoMessages>;
