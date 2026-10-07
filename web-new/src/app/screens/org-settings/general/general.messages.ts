import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { NAME_MAX } from "./general-model";

/** Copy of the General section of Organization > Settings. */
export function useGeneralMessages() {
  const { t } = useLingui();
  return useMemo(
    () => ({
      formLabel: t({
        id: "org-settings.general.form-label",
        message: "Organization details",
        comment:
          "Accessible name of the panel that holds the organization's name and identifiers.",
      }),
      nameLabel: t({
        id: "org-settings.general.name-label",
        message: "Organization name",
        comment: "Label of the field that holds the organization's name.",
      }),
      nameHelp: t({
        id: "org-settings.general.name-help",
        message:
          "Shown in the organization switcher, in invitations and in the activity log. Renaming doesn't change any address or token.",
        comment:
          "Help under the organization name field. It says where the name appears and that renaming is safe.",
      }),
      nameRequired: t({
        id: "org-settings.general.name-required",
        message: "Enter a name for the organization.",
        comment: "Error under the organization name field when it is empty.",
      }),
      nameTooLong: t({
        id: "org-settings.general.name-too-long",
        message: `Use ${{ max: NAME_MAX }} characters or fewer.`,
        comment:
          "Error under the organization name field when it is too long. The number is the limit.",
      }),
      readOnlyReason: t({
        id: "org-settings.general.read-only-reason",
        message:
          "Only an organization owner can rename the organization. Your organization role is read-only.",
        comment:
          "Reason shown on the organization name field when the person cannot change it.",
      }),
      renamed: (name: string) =>
        t({
          id: "org-settings.general.renamed",
          message: `Organization renamed to ${{ name }}`,
          comment:
            "Confirmation shown after the organization is renamed. The placeholder is the new name.",
        }),
      renameFailed: t({
        id: "org-settings.general.rename-failed",
        message: "Couldn't rename the organization.",
        comment:
          "Start of the error shown when renaming fails. The reason follows.",
      }),
      gone: t({
        id: "org-settings.general.gone",
        message: "The organization no longer exists. Reload the page.",
        comment: "Error shown when renaming finds the organization gone.",
      }),
      loadFailed: t({
        id: "org-settings.general.load-failed",
        message: "Couldn't load the organization's details.",
        comment:
          "Title of the error shown when the organization record fails to load. The reason follows.",
      }),
      loading: t({
        id: "org-settings.general.loading",
        message: "Loading the organization's details",
        comment: "Shown while the organization record loads.",
      }),
      termId: t({
        id: "org-settings.general.term-id",
        message: "Organization ID",
        comment:
          "Label of the organization's identifier. ID means identifier. People quote it when they contact support or call the API.",
      }),
      copyId: t({
        id: "org-settings.general.copy-id",
        message: "Copy organization ID",
        comment:
          "Accessible name of the button that copies the organization's identifier.",
      }),
      termCreated: t({
        id: "org-settings.general.term-created",
        message: "Created",
        comment: "Label of the date the organization was created.",
      }),
      factsNote: t({
        id: "org-settings.general.facts-note",
        message:
          "Seats and plan limits are on the Usage and plan page. Tenants are managed on the Tenants page.",
        comment:
          "Note under the organization's identifiers pointing to the pages that hold seats, plan limits and tenants.",
      }),
    }),
    [t],
  );
}
