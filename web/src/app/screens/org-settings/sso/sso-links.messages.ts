import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

/**
 * Copy of the pending account links in the connection drawer of Organization > Settings > Single sign-on, and of the
 * Link an account dialog. A link lets the next sign-in through the connection with an existing account's email become
 * that account; an email match alone never does.
 */
export function useSsoLinksMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      heading: t({
        id: "org-settings.sso.links.heading",
        message: "Account links",
        comment:
          "Heading of the connection drawer's section that lists existing accounts waiting to be linked to this sign-in connection.",
      }),
      help: t({
        id: "org-settings.sso.links.help",
        message:
          "Someone who already has an account here signs in through this connection only once you link it: an email that matches is not enough. A link works once and expires after 7 days.",
        comment:
          "Explains why account links exist. Shown under the Account links heading.",
      }),
      linkAction: t({
        id: "org-settings.sso.links.link-action",
        message: "Link an account",
        comment: "Button that opens the dialog to link an existing account.",
      }),
      empty: t({
        id: "org-settings.sso.links.empty",
        message: "No account is waiting to be linked.",
        comment: "Shown when the connection has no pending account links.",
      }),
      unclaimed: (count: number) =>
        t({
          id: "org-settings.sso.links.unclaimed",
          message: plural(count, {
            one: "# account was added by email and has never signed in. It signs in through this connection only once it is linked.",
            other:
              "# accounts were added by email and have never signed in. They sign in through this connection only once they are linked.",
          }),
          comment:
            "Shown above the Link all button when some accounts have never signed in. The number is how many.",
        }),
      linkUnclaimedAction: (count: number) =>
        t({
          id: "org-settings.sso.links.link-unclaimed-action",
          message: plural(count, {
            one: "Link it",
            other: "Link all #",
          }),
          comment:
            "Button that links every account that has never signed in to this connection. The number is how many.",
        }),
      linkedUnclaimed: (count: number) =>
        t({
          id: "org-settings.sso.links.linked-unclaimed",
          message: plural(count, {
            one: "# account can now sign in through single sign-on once.",
            other: "# accounts can now sign in through single sign-on once.",
          }),
          comment:
            "Toast after linking every account that had never signed in. The number is how many were linked.",
        }),
      linkUnclaimedFailed: t({
        id: "org-settings.sso.links.link-unclaimed-failed",
        message: "Couldn't link the accounts.",
        comment:
          "Error toast when linking the accounts that never signed in failed; the reason follows.",
      }),
      loading: t({
        id: "org-settings.sso.links.loading",
        message: "Loading account links",
        comment: "Accessible label of the spinner while the links load.",
      }),
      loadFailed: t({
        id: "org-settings.sso.links.load-failed",
        message: "Couldn't load the account links.",
        comment:
          "Error shown when the pending account links could not be read.",
      }),
      retry: t({
        id: "org-settings.sso.links.retry",
        message: "Try again",
        comment: "Button that loads the account links again.",
      }),
      anySubject: t({
        id: "org-settings.sso.links.any-subject",
        message: "Any identity",
        comment:
          "Shown for a link that any identity provider account with the email may use (no subject was named).",
      }),
      onlySubject: (subject: string) =>
        t({
          id: "org-settings.sso.links.only-subject",
          message: `Only ${subject}`,
          comment:
            "Shown for a link only one identity provider account may use. The placeholder is that account's subject identifier.",
        }),
      expires: t({
        id: "org-settings.sso.links.expires",
        message: "Expires",
        comment: "Label before the time a pending link stops working.",
      }),
      revokeAction: t({
        id: "org-settings.sso.links.revoke-action",
        message: "Revoke",
        comment:
          "Button that removes a pending account link before it is used.",
      }),
      revokeLabel: (email: string) =>
        t({
          id: "org-settings.sso.links.revoke-label",
          message: `Revoke the link for ${email}`,
          comment:
            "Accessible name of the Revoke button of one link. The placeholder is the account's email.",
        }),
      revoked: (email: string) =>
        t({
          id: "org-settings.sso.links.revoked",
          message: `The link for ${email} was revoked.`,
          comment:
            "Toast after a pending link is revoked. The placeholder is the account's email.",
        }),
      revokeFailed: t({
        id: "org-settings.sso.links.revoke-failed",
        message: "Couldn't revoke the link.",
        comment:
          "Error toast when a pending link could not be revoked; the reason follows.",
      }),
      readOnlyReason: t({
        id: "org-settings.sso.links.read-only-reason",
        message: "Only an organization owner can link accounts.",
        comment: "Why the link controls are unavailable to an auditor.",
      }),

      dialogTitle: (connection: string) =>
        t({
          id: "org-settings.sso.links.dialog-title",
          message: `Link an account to ${connection}`,
          comment:
            "Title of the dialog. The placeholder is the sign-in connection's name.",
        }),
      dialogDescription: t({
        id: "org-settings.sso.links.dialog-description",
        message:
          "The next time someone signs in through this connection with this email, they get this account: its tenants and its organization role. Any identity it had on the connection is replaced, and its sessions and API tokens end. The link works once and expires after 7 days.",
        comment: "Explains what linking does, in the Link an account dialog.",
      }),
      emailLabel: t({
        id: "org-settings.sso.links.email-label",
        message: "Account email",
        comment: "Label of the field for the existing account's email.",
      }),
      emailHelp: t({
        id: "org-settings.sso.links.email-help",
        message: "An account of this organization. A new person needs no link.",
        comment: "Help under the account email field.",
      }),
      emailRequired: t({
        id: "org-settings.sso.links.email-required",
        message: "Enter the account's email.",
        comment: "Validation message when the email field is empty.",
      }),
      subjectLabel: t({
        id: "org-settings.sso.links.subject-label",
        message: "Identity provider subject (optional)",
        comment:
          "Label of the optional field that limits the link to one identity provider account, by its subject identifier.",
      }),
      subjectHelp: t({
        id: "org-settings.sso.links.subject-help",
        message:
          "The person's sub claim (OpenID Connect) or NameID (SAML). With it, only that identity can use the link.",
        comment:
          "Help under the subject field. sub and NameID are protocol terms and stay untranslated.",
      }),
      submit: t({
        id: "org-settings.sso.links.submit",
        message: "Link account",
        comment: "Submit button of the Link an account dialog.",
      }),
      linked: (email: string) =>
        t({
          id: "org-settings.sso.links.linked",
          message: `${email} can now sign in through single sign-on once.`,
          comment:
            "Toast after a link is armed. The placeholder is the account's email.",
        }),
      linkFailed: t({
        id: "org-settings.sso.links.link-failed",
        message: "Couldn't link the account.",
        comment:
          "Error when the link could not be created; the reason follows.",
      }),
    }),
    [t],
  );
}

export type SsoLinksMessages = ReturnType<typeof useSsoLinksMessages>;
