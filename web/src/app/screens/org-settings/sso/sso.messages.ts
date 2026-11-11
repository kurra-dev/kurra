import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { DEFAULT_SCOPES, NAME_MAX } from "./sso-model";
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
      configManagedTitle: t({
        id: "org-settings.sso.config-managed.title",
        message: "Single sign-on is set in the server's config file",
        comment:
          "Heading of the note on a self-hosted server, where single sign-on cannot be changed in the console.",
      }),
      configManagedBody: t({
        id: "org-settings.sso.config-managed.body-rules",
        message:
          "To change a connection, edit auth.mode, auth.oidc or auth.saml, and auth.mapping.org_roles in the config file, then restart the server. Each tenant's sign-in rules are edited under Organization → Tenants.",
        comment:
          "Body of the note on a self-hosted server. auth.mode, auth.oidc, auth.saml and auth.mapping.org_roles are config file keys: keep them as they are, untranslated. Sign-in rules decide which role people get in a tenant; Organization → Tenants is a menu path.",
      }),
      managedBadge: t({
        id: "org-settings.sso.managed-badge",
        message: "From config file",
        comment:
          "Small label on a single sign-on connection that the server's config file defines, so it cannot be changed in the console.",
      }),
      introSecurity: t({
        id: "org-settings.sso.intro-rules",
        message:
          "A connection lets people sign in with your identity provider. Each tenant's sign-in rules decide which role a person gets there, from what the provider says about them.",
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
          "Where Kurra reads the provider's sign-in endpoints from. Private addresses are refused.",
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
        comment: "Label of the field for Kurra's own SAML entity ID.",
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
          "Change the name or how Kurra reaches the identity provider. The protocol cannot change.",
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
        id: "org-settings.sso.delete-consequence-tenant-rules",
        message: "Every tenant's sign-in rules for it are deleted with it.",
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
          "Copy each value into the matching field of the application you created for Kurra.",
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
        comment: "Label of Kurra's own SAML entity ID.",
      }),
      urlMetadata: t({
        id: "org-settings.sso.url-metadata",
        message: "Service provider metadata URL",
        comment: "Label of the address of Kurra's SAML metadata document.",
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
    };
  }, [t]);
}

export type SsoMessages = ReturnType<typeof useSsoMessages>;
