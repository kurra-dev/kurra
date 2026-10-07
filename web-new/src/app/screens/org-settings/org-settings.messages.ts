import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import type { Edition } from "../../lib/types-shell";

/** Used for the route key and the title bar, which are not shown as page copy. */
export const ORG_SETTINGS_ROUTE_KEY = "organization/settings";

/** Copy of the Organization > Settings shell: the page header, the states around the sections and the locked state. */
export function useOrgSettingsMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      pageTitle: t({
        id: "org-settings.page-title",
        message: "Organization settings",
        comment:
          "Heading of the page that holds settings for the whole organization.",
      }),
      documentTitle: t({
        id: "org-settings.document-title",
        message: "Organization settings | kurra",
        comment:
          "Browser tab title of the Organization settings page. kurra is the product name and stays lowercase.",
      }),
      description: t({
        id: "org-settings.description",
        message:
          "Who your organization is and the limits that apply to all of its tenants.",
        comment:
          "Subtitle of the Organization settings page. A tenant is a team or business unit inside the organization.",
      }),
      sectionsLabel: t({
        id: "org-settings.sections-label",
        message: "Sections of organization settings",
        comment:
          "Accessible name of the list of links that jump to a section of the Organization settings page.",
      }),
      loading: t({
        id: "org-settings.loading",
        message: "Loading organization settings",
        comment: "Shown while the organization settings page loads.",
      }),
      noAccessTitle: t({
        id: "org-settings.no-access-title",
        message: "You can't open organization settings",
        comment:
          "Title of the state shown to a person who may not read organization settings.",
      }),
      noAccessDescription: t({
        id: "org-settings.no-access-description",
        message:
          "Organization settings need an organization role. Ask an organization owner to grant you one on the Organization members page.",
        comment:
          "Explains why the Organization settings page is empty and where organization access comes from.",
      }),
      readOnlyNote: t({
        id: "org-settings.read-only-note",
        message:
          "You can read these settings but not change them. Only an organization owner can.",
        comment:
          "Note at the top of the Organization settings page for a person who holds a read-only organization role.",
      }),
      lockedTitle: (feature: string) =>
        t({
          id: "org-settings.locked-title",
          message: `${{ feature }} isn't in your plan`,
          comment:
            "Title of the locked state of a section of the Organization settings page. The placeholder is the name of a feature, for example Network allowlist.",
        }),
      lockedDescription: (feature: string) =>
        t({
          id: "org-settings.locked-description",
          message: `Your organization's plan doesn't include ${{ feature }}. Upgrade the plan to use it.`,
          comment:
            "Explains the locked state of a section of the Organization settings page. The placeholder is the name of a feature.",
        }),
      lockedLicense: t({
        id: "org-settings.locked-license",
        message: "Requires Enterprise",
        comment:
          "Short label saying a feature needs the Enterprise plan. Enterprise is a plan name.",
      }),
      lockedAction: t({
        id: "org-settings.locked-action",
        message: "Contact sales",
        comment: "Link that opens an email to the sales team.",
      }),
      lockedMailSubject: (feature: string) =>
        t({
          id: "org-settings.locked-mail-subject",
          message: `Enterprise plan: ${{ feature }}`,
          comment:
            "Subject line of the email that the Contact sales link opens. Enterprise is a plan name. The placeholder is a feature name.",
        }),
      editionName: (edition: Edition) =>
        ({
          oss: t({
            id: "org-settings.edition-oss",
            message: "the open-source edition",
            comment:
              "Names the open-source edition of kurra, in a sentence such as 'X isn't available on the open-source edition'.",
          }),
          enterprise: t({
            id: "org-settings.edition-enterprise",
            message: "the self-hosted enterprise edition",
            comment:
              "Names the self-hosted enterprise edition of kurra, in a sentence such as 'X isn't available on the self-hosted enterprise edition'.",
          }),
          saas: t({
            id: "org-settings.edition-saas",
            message: "kurra's hosted service",
            comment:
              "Names kurra's hosted service, in a sentence such as 'X isn't available on kurra's hosted service'. kurra is the product name and stays lowercase.",
          }),
        })[edition],
      editionNote: (feature: string, edition: string) =>
        t({
          id: "org-settings.edition-note",
          message: `${{ feature }} isn't available on ${{ edition }}.`,
          comment:
            "Note on the Organization settings page saying a feature can't be used on this edition of kurra. The first placeholder is a feature name, the second names the edition, for example kurra's hosted service.",
        }),
      loadFailedTitle: t({
        id: "org-settings.load-failed-title",
        message: "Couldn't load this section.",
        comment:
          "Title of the error shown when a section of the Organization settings page fails to load. The reason follows.",
      }),
      retry: t({
        id: "org-settings.retry",
        message: "Try again",
        comment: "Button that loads a section of the settings page again.",
      }),
      unsavedChanges: t({
        id: "org-settings.unsaved-changes",
        message: "Unsaved changes",
        comment:
          "Status text beside the Save button of a settings form that has changes not yet saved.",
      }),
      discard: t({
        id: "org-settings.discard",
        message: "Discard changes",
        comment:
          "Button that throws away the changes made in a settings form since it was last saved.",
      }),
      save: t({
        id: "org-settings.save",
        message: "Save changes",
        comment: "Button that saves a settings form.",
      }),
      saveFailed: (reason: string) =>
        t({
          id: "org-settings.save-failed",
          message: `Couldn't save. ${{ reason }}`,
          comment:
            "Error shown above the Save button when saving a settings form fails. The placeholder is the reason, a full sentence.",
        }),
      readOnlyReason: t({
        id: "org-settings.read-only-reason",
        message:
          "Only an organization owner can change this. Your organization role is read-only.",
        comment:
          "Reason shown on a setting the person can read but not change, because only organization owners can change it.",
      }),
    }),
    [t],
  );
}
