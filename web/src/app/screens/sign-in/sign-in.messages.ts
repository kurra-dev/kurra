import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

/** The failure codes the sign-in callback can put in the address (`?error=`). Anything else reads as `internal`. */
export const SIGN_IN_ERROR_CODES = [
  "access_denied",
  "provider_error",
  "invalid_state",
  "exchange_failed",
  "identity_failed",
  "signup_disabled",
  "email_required",
  "seat_limit",
  "internal",
] as const;
export type SignInErrorCode = (typeof SIGN_IN_ERROR_CODES)[number];

export interface SignInErrorCopy {
  title: string;
  body: string;
}

// All copy for the sign-in page, the bare page where a signed-out person continues with GitHub.
export function useSignInMessages() {
  const { t } = useLingui();
  return useMemo(() => {
    const errors: Record<SignInErrorCode, SignInErrorCopy> = {
      access_denied: {
        title: t({
          id: "sign-in.error.access-denied.title",
          message: "Sign-in was cancelled",
          comment:
            "Heading of the message shown when the person declined to let Kurra use their GitHub account.",
        }),
        body: t({
          id: "sign-in.error.access-denied.body",
          message:
            "GitHub didn't give Kurra access, so you're not signed in. Try again when you're ready.",
          comment:
            "Explains that the person declined access on GitHub and can try again. GitHub is a product name.",
        }),
      },
      provider_error: {
        title: t({
          id: "sign-in.error.provider-error.title",
          message: "GitHub couldn't finish signing you in",
          comment:
            "Heading of the message shown when GitHub reported a problem during sign-in. GitHub is a product name.",
        }),
        body: t({
          id: "sign-in.error.provider-error.body",
          message:
            "GitHub reported a problem. Try again, and ask your administrator for help if it keeps happening.",
          comment:
            "Tells the person to retry after a problem reported by GitHub, and whom to ask if it persists. An administrator is a person who manages Kurra for their organization.",
        }),
      },
      invalid_state: {
        title: t({
          id: "sign-in.error.invalid-state.title",
          message: "This sign-in attempt expired",
          comment:
            "Heading of the message shown when the sign-in took too long or was started somewhere else, so it cannot be completed.",
        }),
        body: t({
          id: "sign-in.error.invalid-state.body",
          message:
            "The sign-in took too long, or it was started in another tab or browser. Start again from here.",
          comment:
            "Explains why a sign-in attempt cannot be completed and tells the person to start again on this page.",
        }),
      },
      exchange_failed: {
        title: t({
          id: "sign-in.error.exchange-failed.title",
          message: "Couldn't confirm your GitHub sign-in",
          comment:
            "Heading of the message shown when GitHub did not accept the sign-in when Kurra checked it. GitHub is a product name.",
        }),
        body: t({
          id: "sign-in.error.exchange-failed.body",
          message: "GitHub didn't accept the sign-in. Try again.",
          comment:
            "Tells the person GitHub refused the sign-in and they can retry. GitHub is a product name.",
        }),
      },
      identity_failed: {
        title: t({
          id: "sign-in.error.identity-failed.title",
          message: "Couldn't read your GitHub account",
          comment:
            "Heading of the message shown when Kurra could not get the person's account details from GitHub. GitHub is a product name.",
        }),
        body: t({
          id: "sign-in.error.identity-failed.body",
          message:
            "Kurra couldn't get your account details from GitHub. Try again in a moment.",
          comment:
            "Says the account details could not be fetched and a retry shortly may work. Kurra and GitHub are product names.",
        }),
      },
      signup_disabled: {
        title: t({
          id: "sign-in.error.signup-disabled.title",
          message: "There's no account for this GitHub user",
          comment:
            "Heading of the message shown when the person has no Kurra account and this server does not let people create one by themselves.",
        }),
        body: t({
          id: "sign-in.error.signup-disabled.body",
          message:
            "This Kurra server doesn't allow new sign-ups. Ask an administrator to invite you, then sign in again.",
          comment:
            "Tells the person new accounts are not created automatically here and they need an invitation from an administrator, a person who manages Kurra for their organization.",
        }),
      },
      email_required: {
        title: t({
          id: "sign-in.error.email-required.title",
          message: "Kurra needs a verified email",
          comment:
            "Heading of the message shown when the GitHub account has no verified email address that Kurra can read.",
        }),
        body: t({
          id: "sign-in.error.email-required.body",
          message:
            "Add a verified email address to your GitHub account, let Kurra read it, then sign in again.",
          comment:
            "Tells the person what to change on their GitHub account so sign-in can work. GitHub is a product name.",
        }),
      },
      seat_limit: {
        title: t({
          id: "sign-in.error.seat-limit.title",
          message: "This organization is full",
          comment:
            "Heading of the message shown when the organization the person belongs to has no free member seats.",
        }),
        body: t({
          id: "sign-in.error.seat-limit.body",
          message:
            "It has reached its member limit. Ask an administrator to free a seat, then try again.",
          comment:
            "Explains the member limit was reached and whom to ask. An administrator is a person who manages the organization.",
        }),
      },
      internal: {
        title: t({
          id: "sign-in.error.internal.title",
          message: "Something went wrong",
          comment:
            "Heading of the message shown when sign-in failed for a reason on the server, or for a reason this page does not know.",
        }),
        body: t({
          id: "sign-in.error.internal.body",
          message:
            "Kurra couldn't finish signing you in. Try again, and contact your administrator if it continues.",
          comment:
            "Tells the person sign-in failed and to retry. An administrator is a person who manages Kurra for their organization.",
        }),
      },
    };

    return {
      documentTitle: t({
        id: "sign-in.document-title",
        message: "Sign in | Kurra",
        comment:
          "Browser tab title of the sign-in page. Kurra is the product name.",
      }),
      title: t({
        id: "sign-in.title",
        message: "Sign in to Kurra",
        comment: "Heading of the sign-in page. Kurra is the product name.",
      }),
      intro: t({
        id: "sign-in.intro",
        message: "Open your organization's package gateway.",
        comment:
          "One sentence under the heading saying what signing in gives access to. The gateway is Kurra: it sits between builds and package registries.",
      }),
      tagline: t({
        id: "sign-in.tagline",
        message:
          "Kurra sits in front of the package registries your builds already use. It caches each package, scans it, and checks it against your policies before it reaches a build.",
        comment:
          "Short description of the product, shown beside the sign-in form on wide screens. Kurra is the product name. A package registry is a service such as npm or PyPI that hosts packages.",
      }),
      brandRegionLabel: t({
        id: "sign-in.brand-region-label",
        message: "About Kurra",
        comment:
          "Spoken name of the area beside the sign-in form that describes the product. Kurra is the product name.",
      }),
      ecosystemsLabel: t({
        id: "sign-in.ecosystems-label",
        message: "Supported package registries",
        comment:
          "Spoken name of the list of package ecosystems (npm, PyPI, Maven and so on) Kurra works with.",
      }),
      continueWithGithub: t({
        id: "sign-in.continue-with-github",
        message: "Continue with GitHub",
        comment:
          "Label of the main button that starts signing in with a GitHub account. GitHub is a product name.",
      }),
      continueWithSso: (name: string) =>
        t({
          id: "sign-in.continue-with-sso",
          message: `Continue with ${{ name }}`,
          comment:
            "Label of the main button that starts single sign-on. The placeholder is the sign-in connection's name as the server's administrator set it, such as Corporate SSO.",
        }),
      continueWithSsoFallback: t({
        id: "sign-in.continue-with-sso-fallback",
        message: "Continue with single sign-on",
        comment:
          "Label of the main button that starts single sign-on when the connection has no name. Single sign-on means signing in with the company's own identity provider.",
      }),
      ssoNote: t({
        id: "sign-in.sso-note",
        message:
          "Use your company account to sign in. Your Kurra account is set up the first time you do, and your administrator decides what you can access.",
        comment:
          "Note under the single sign-on button. The company account is the one from the company's login service, such as Okta or Entra ID; its groups decide which organization and tenants the person can use.",
      }),
      githubOnlyNote: t({
        id: "sign-in.github-only-note",
        message:
          "Kurra signs you in with your GitHub account, so there's no separate password.",
        comment:
          "Note under the sign-in button when GitHub is the only way to sign in. GitHub is a product name.",
      }),
      firstTimeNote: t({
        id: "sign-in.first-time-note",
        message:
          "First time here? Signing in creates your account. If you've been invited to an organization, you can join it straight away. If not, you can create one where that's allowed, or ask an administrator to invite you.",
        comment:
          "Note under the sign-in button for new people: what happens after the first sign-in. Some installations don't let people create their own organization, hence 'where that's allowed'. An organization is the top-level group that owns teams and settings in Kurra.",
      }),
      footer: t({
        id: "sign-in.footer",
        message: "kurra.dev",
        comment:
          "The product's web address, shown small at the bottom. Not translated.",
      }),

      // Checking which sign-in methods the server offers.
      loading: t({
        id: "sign-in.loading",
        message: "Checking sign-in options",
        comment:
          "Spoken and shown while the page asks the server which ways to sign in are available.",
      }),
      loadFailedTitle: t({
        id: "sign-in.load-failed.title",
        message: "Couldn't check sign-in options",
        comment:
          "Heading of the message shown when the page could not ask the server which ways to sign in exist.",
      }),
      loadFailedBody: t({
        id: "sign-in.load-failed.body",
        message:
          "Kurra couldn't reach the server. Check your connection and try again.",
        comment:
          "Explains the server could not be reached and suggests checking the network. Kurra is the product name.",
      }),
      tryAgain: t({
        id: "sign-in.try-again",
        message: "Try again",
        comment:
          "Label of the button that repeats the failed check of sign-in options.",
      }),
      notConfiguredTitle: t({
        id: "sign-in.not-configured.title",
        message: "Sign-in isn't set up",
        comment:
          "Heading of the message shown when the server has no way to sign in configured.",
      }),
      notConfiguredBody: t({
        id: "sign-in.not-configured.body",
        message:
          "This Kurra server has no sign-in method yet. Whoever runs it sets one with auth.mode in the server's config file. Until then, the API and package clients work with a token.",
        comment:
          "Tells the person the server offers no way to sign in, who can fix that, and what still works. Kurra is a product name; auth.mode is a setting name, not translated.",
      }),

      // The sign-in just failed (the address carries a code).
      error: (code: string): SignInErrorCopy =>
        (SIGN_IN_ERROR_CODES as readonly string[]).includes(code)
          ? errors[code as SignInErrorCode]
          : errors.internal,
    };
  }, [t]);
}
