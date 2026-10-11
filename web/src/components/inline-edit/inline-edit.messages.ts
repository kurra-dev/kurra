import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type InlineEditMessages = {
  editLabel: (label: string) => string;
  groupLabel: (label: string) => string;
  saveLabel: string;
  cancelLabel: string;
  savedAnnouncement: (value: string) => string;
  unchangedReason: string;
  otherEditPendingAnnouncement: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useInlineEditMessages(): InlineEditMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      editLabel: (label) =>
        t({
          id: "inline-edit.edit-label",
          message: `Edit ${label}`,
          comment:
            "Accessible name of the button that starts editing a value in place. The placeholder is a lowercase noun phrase for the value, for example tenant name. Edit is a verb.",
        }),
      groupLabel: (label) =>
        t({
          id: "inline-edit.group-label",
          message: `Edit ${label}`,
          comment:
            "Accessible name of the group that holds the field while a value is being edited in place. The placeholder is a lowercase noun phrase for the value, for example tenant name. Edit is a verb.",
        }),
      saveLabel: t({
        id: "inline-edit.save-label",
        message: "Save",
        comment:
          "Accessible name of the button that keeps the edited value. A verb.",
      }),
      cancelLabel: t({
        id: "inline-edit.cancel-label",
        message: "Cancel",
        comment:
          "Accessible name of the button that discards the edit and restores the previous value.",
      }),
      savedAnnouncement: (value) =>
        t({
          id: "inline-edit.saved-announcement",
          message: `Saved as ${value}`,
          comment:
            "Announced to screen readers after an edit is saved. The placeholder is the new value.",
        }),
      unchangedReason: t({
        id: "inline-edit.unchanged-reason",
        message: "No changes to save",
        comment:
          "Why the Save button isn't available: the value is the same as before. A fragment, no period.",
      }),
      otherEditPendingAnnouncement: t({
        id: "inline-edit.other-edit-pending-announcement",
        message: "Save or cancel your current edit first.",
        comment:
          "Announced to screen readers when the person starts a second in-place edit before finishing the first.",
      }),
    }),
    [t],
  );
}
