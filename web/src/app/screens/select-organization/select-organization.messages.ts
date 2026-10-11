import { useMemo } from "react";
import { plural } from "@lingui/core/macro";
import { useLingui } from "@lingui/react/macro";

// All copy for the select organization page, where a person who belongs to several organizations picks one after
// signing in with GitHub.
export function useSelectOrganizationMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      documentTitle: t({
        id: "select-organization.document-title",
        message: "Choose an organization | kurra",
        comment:
          "Browser tab title of the page where a person picks which organization to open after signing in. kurra is the product name and stays lowercase.",
      }),
      loading: t({
        id: "select-organization.loading",
        message: "Loading your organizations",
        comment:
          "Accessible name of the loading indicator while kurra looks up the organizations the person belongs to.",
      }),
      signInAgain: t({
        id: "select-organization.sign-in-again",
        message: "Sign in again",
        comment:
          "Button that returns to the sign-in page so the person can start the sign-in over.",
      }),
      tryAgain: t({
        id: "select-organization.try-again",
        message: "Try again",
        comment:
          "Button that repeats the lookup of the person's organizations after it failed.",
      }),

      // Link that cannot be used.
      invalidTitle: t({
        id: "select-organization.invalid-title",
        message: "This sign-in link can't be used",
        comment:
          "Heading shown when the link from the GitHub sign-in is missing, invalid, or expired.",
      }),
      invalidBody: t({
        id: "select-organization.invalid-body",
        message:
          "The link is missing, invalid, or has expired, and each link works once. Sign in again to get a new one.",
        comment:
          "Explains the invalid sign-in link heading and what to do next. Each link works one time only.",
      }),
      expiredTitle: t({
        id: "select-organization.expired-title",
        message: "Your sign-in has expired",
        comment:
          "Heading shown when choosing an organization fails because the link was already used or ran out of time.",
      }),
      expiredBody: t({
        id: "select-organization.expired-body",
        message:
          "Nothing was changed. Sign in again to choose an organization.",
        comment:
          "Explains the expired sign-in heading. Nothing was changed means no session was started.",
      }),
      goneTitle: t({
        id: "select-organization.gone-title",
        message: "That organization isn't available",
        comment:
          "Heading shown when the person picked an organization they no longer belong to.",
      }),
      goneBody: t({
        id: "select-organization.gone-body",
        message:
          "You may have been removed from it. Sign in again to see the organizations you belong to now.",
        comment:
          "Explains the heading above and what to do next. Signing in again gives a fresh list.",
      }),
      loadFailedTitle: t({
        id: "select-organization.load-failed-title",
        message: "Couldn't load your organizations",
        comment:
          "Heading of the error shown when the list of organizations could not be loaded for a reason other than an unusable link.",
      }),

      // Who is signing in.
      signedInAs: (login: string) =>
        t({
          id: "select-organization.signed-in-as",
          message: `Signed in as ${{ login }}`,
          comment:
            "Names the GitHub account that is signing in. The placeholder is the GitHub username.",
        }),
      memberOf: (count: number) =>
        t({
          id: "select-organization.member-of",
          message: plural(count, {
            one: "via GitHub, member of # organization",
            other: "via GitHub, member of # organizations",
          }),
          comment:
            "Under the signed in name, says the sign-in used GitHub and how many organizations the account belongs to. GitHub is a product name.",
        }),

      // The list.
      title: t({
        id: "select-organization.title",
        message: "Choose an organization",
        comment:
          "Heading of the page where the person picks which organization to open.",
      }),
      description: t({
        id: "select-organization.description",
        message:
          "This GitHub account belongs to more than one organization. Pick the one to open. You can switch later from the top bar.",
        comment:
          "Explains the page. An organization is the top-level group that owns teams and settings in kurra. GitHub is a product name.",
      }),
      listLabel: t({
        id: "select-organization.list-label",
        message: "Organizations",
        comment:
          "Accessible name of the list of organizations the person can open.",
      }),
      tenantCount: (count: number) =>
        t({
          id: "select-organization.tenant-count",
          message: plural(count, { one: "# tenant", other: "# tenants" }),
          comment:
            "How many tenants (teams or business units) an organization has, shown under its name.",
        }),
      rowDescription: (role: string, tenants: string) =>
        t({
          id: "select-organization.row-description",
          message: `${{ role }}, ${{ tenants }}`,
          comment:
            "Secondary line of an organization in the list. The first placeholder is the person's role there, the second how many tenants it has.",
        }),
      noOrganizations: t({
        id: "select-organization.no-organizations",
        message: "This GitHub account doesn't belong to any organization now.",
        comment:
          "Shown instead of the list when the account no longer belongs to any organization.",
      }),
      openingOrganization: (name: string) =>
        t({
          id: "select-organization.opening-organization",
          message: `Opening ${{ name }}`,
          comment:
            "Accessible name of the loading indicator while the console opens the chosen organization. The placeholder is the organization name.",
        }),
      chooseFailedTitle: t({
        id: "select-organization.choose-failed-title",
        message: "Couldn't open the organization",
        comment:
          "Heading of the error shown when opening the chosen organization fails.",
      }),

      // Create an organization.
      createNew: t({
        id: "select-organization.create-new",
        message: "Create an organization",
        comment:
          "Secondary button that leaves the list and goes to the form for creating another organization.",
      }),
      createFailedTitle: t({
        id: "select-organization.create-failed-title",
        message: "Couldn't start a new organization",
        comment:
          "Heading of the error shown when the button for creating a new organization fails.",
      }),
    }),
    [t],
  );
}
