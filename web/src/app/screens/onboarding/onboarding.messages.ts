import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

// All copy for the onboarding page, the page a new GitHub identity lands on before it has a session.
export function useOnboardingMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      documentTitle: t({
        id: "onboarding.document-title",
        message: "Finish signing in | kurra",
        comment:
          "Browser tab title of the page shown after signing in with GitHub for the first time. kurra is the product name and stays lowercase.",
      }),
      loading: t({
        id: "onboarding.loading",
        message: "Checking your sign-in",
        comment:
          "Accessible name of the loading indicator while kurra checks the link from the GitHub sign-in.",
      }),
      signInAgain: t({
        id: "onboarding.sign-in-again",
        message: "Sign in again",
        comment:
          "Button that returns to the sign-in page so the person can start the sign-in over.",
      }),

      // Link that cannot be used.
      invalidTitle: t({
        id: "onboarding.invalid-title",
        message: "This sign-in link can't be used",
        comment:
          "Heading shown when the link from the GitHub sign-in is missing, invalid, or expired.",
      }),
      invalidBody: t({
        id: "onboarding.invalid-body",
        message:
          "The link is missing, invalid, or has expired, and each link works once. Sign in again to get a new one.",
        comment:
          "Explains the invalid sign-in link heading and what to do next. Each link works one time only.",
      }),
      expiredTitle: t({
        id: "onboarding.expired-title",
        message: "Your sign-in has expired",
        comment:
          "Heading shown when finishing the GitHub sign-in fails because the link was already used or ran out of time.",
      }),
      expiredBody: t({
        id: "onboarding.expired-body",
        message:
          "Nothing was changed. Sign in again to finish joining or to create your organization.",
        comment:
          "Explains the expired sign-in heading. Nothing was changed means no organization or membership was created.",
      }),

      // Who is signing in.
      signedInAs: (login: string) =>
        t({
          id: "onboarding.signed-in-as",
          message: `Signed in as ${{ login }}`,
          comment:
            "Names the GitHub account that is signing in. The placeholder is the GitHub username.",
        }),
      viaGithub: t({
        id: "onboarding.via-github",
        message: "via GitHub",
        comment:
          "Under the signed in name, says the sign-in used GitHub. GitHub is a product name.",
      }),
      viaGithubNoOrganization: t({
        id: "onboarding.via-github-no-organization",
        message: "via GitHub, not yet a member of any organization",
        comment:
          "Under the signed in name, says the sign-in used GitHub and that the account belongs to no kurra organization yet.",
      }),

      // The invitation.
      inviteTitle: t({
        id: "onboarding.invite-title",
        message: "You're invited",
        comment:
          "Heading of the page when an administrator has invited the signing in person to a tenant.",
      }),
      inviterFallback: t({
        id: "onboarding.inviter-fallback",
        message: "An administrator",
        comment:
          "Stands for the person who sent an invitation when their email address is not known. It begins a sentence.",
      }),
      inviteExpires: t({
        id: "onboarding.invite-expires",
        message: "Expires",
        comment:
          "Label before the date and time when an invitation stops working.",
      }),
      acceptInvite: t({
        id: "onboarding.accept-invite",
        message: "Accept invitation",
        comment:
          "Button that accepts the invitation, signs the person in, and opens the console.",
      }),
      createInstead: t({
        id: "onboarding.create-instead",
        message: "Create an organization",
        comment:
          "Secondary button under the invitation that reveals the form for creating a new organization.",
      }),
      inviteGoneTitle: t({
        id: "onboarding.invite-gone-title",
        message: "This invitation is no longer available",
        comment:
          "Heading of the notice shown when the invitation was withdrawn or has expired before it was accepted.",
      }),
      inviteGoneBody: t({
        id: "onboarding.invite-gone-body",
        message:
          "It may have been withdrawn or may have expired. Ask an administrator to invite you again, or create your own organization below.",
        comment:
          "Explains that the invitation can't be accepted and what to do next.",
      }),
      inviteGoneBodyNoCreate: t({
        id: "onboarding.invite-gone-body-no-create",
        message:
          "It may have been withdrawn or may have expired. Ask an administrator to invite you again.",
        comment:
          "Explains that the invitation can't be accepted and what to do next, on a deployment where people can't create their own organization.",
      }),
      acceptFailedTitle: t({
        id: "onboarding.accept-failed-title",
        message: "Couldn't accept the invitation",
        comment:
          "Heading of the error shown when accepting the invitation fails.",
      }),
      seatLimit: t({
        id: "onboarding.seat-limit",
        message:
          "This organization has no free seats. Ask an administrator there to make room, then try again.",
        comment:
          "Shown when accepting an invitation fails because the organization reached its plan limit on members.",
      }),

      // No invitation, and creating an organization is not allowed here.
      noInviteTitle: t({
        id: "onboarding.no-invite-title",
        message: "No invitation found for this GitHub account",
        comment:
          "Heading shown when the signed in GitHub account has no invitation and this kurra deployment does not let people create their own organization.",
      }),
      noInviteBody: t({
        id: "onboarding.no-invite-body",
        message:
          "Ask an administrator to invite your GitHub username, then sign in again.",
        comment:
          "Tells the person what to do when they have no invitation. The username is their GitHub account name.",
      }),

      // Create an organization.
      createTitleFirst: t({
        id: "onboarding.create-title-first",
        message: "Create your organization",
        comment:
          "Heading of the form for creating the person's first organization.",
      }),
      createTitleAnother: t({
        id: "onboarding.create-title-another",
        message: "Create a new organization",
        comment:
          "Heading of the form for creating another organization, for a person who already belongs to at least one.",
      }),
      createDescriptionFirst: t({
        id: "onboarding.create-description-first",
        message:
          "This GitHub account isn't a member of any kurra organization yet. Creating one makes you its first owner, with one tenant to get started.",
        comment:
          "Explains the create organization form. A tenant is a team or business unit inside an organization.",
      }),
      createDescriptionAnother: t({
        id: "onboarding.create-description-another",
        message:
          "This creates a new organization with you as its first owner, alongside the ones you already belong to.",
        comment:
          "Explains the create organization form for a person who already belongs to other organizations.",
      }),
      createDescriptionAfterInvite: t({
        id: "onboarding.create-description-after-invite",
        message:
          "Creating an organization makes you its first owner, with one tenant to get started. You can still be invited to other organizations later.",
        comment:
          "Explains the create organization form when the person was invited elsewhere and chose to create their own instead.",
      }),
      orgNameLabel: t({
        id: "onboarding.org-name-label",
        message: "Organization name",
        comment: "Label of the field for the new organization's name.",
      }),
      orgNamePlaceholder: t({
        id: "onboarding.org-name-placeholder",
        message: "Acme Corp",
        comment:
          "Example organization name shown inside the empty field. Acme Corp is a made-up company.",
      }),
      orgNameRequired: t({
        id: "onboarding.org-name-required",
        message: "Enter an organization name.",
        comment: "Error under the organization name field when it is empty.",
      }),
      tenantNameLabel: t({
        id: "onboarding.tenant-name-label",
        message: "First tenant name",
        comment:
          "Label of the field for the name of the first tenant (a team or business unit) in the new organization.",
      }),
      tenantNameDescription: t({
        id: "onboarding.tenant-name-description",
        message:
          "You can rename it or add more tenants later, under Organization.",
        comment:
          "Help text under the first tenant name field. Organization is a section of the console.",
      }),
      tenantNameRequired: t({
        id: "onboarding.tenant-name-required",
        message: "Enter a tenant name.",
        comment: "Error under the tenant name field when it is empty.",
      }),
      createSubmit: t({
        id: "onboarding.create-submit",
        message: "Create organization",
        comment:
          "Button that creates the organization, signs the person in, and opens the console.",
      }),
      createFailedTitle: t({
        id: "onboarding.create-failed-title",
        message: "Couldn't create the organization",
        comment:
          "Heading of the error shown when creating the organization fails.",
      }),
      joinNote: t({
        id: "onboarding.join-note",
        message:
          "Joining an existing organization instead? Ask an administrator there to invite your GitHub account under Access, Users. The next time you sign in, you'll land in their console.",
        comment:
          "Note under the create organization form. Access and Users are names of console sections.",
      }),
    }),
    [t],
  );
}
