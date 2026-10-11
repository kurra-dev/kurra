import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type CreateEditMessages = {
  cancelLabel: string;
  guardPrompt: string;
  guardDescription: string;
  keepEditingLabel: string;
  discardLabel: string;
  unsavedChanges: string;
  noChangesReason: string;
  errorSummaryTitle: (count: number) => string;
  requiredLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useCreateEditMessages(): CreateEditMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      cancelLabel: t({
        id: "create-edit-form.cancel-label",
        message: "Cancel",
        comment:
          "Button that closes the create or edit form without saving. Asks to confirm first if there are unsaved changes.",
      }),
      guardPrompt: t({
        id: "create-edit-form.guard-prompt",
        message: "Discard changes?",
        comment:
          "Title of the question shown when someone closes the form with unsaved changes.",
      }),
      guardDescription: t({
        id: "create-edit-form.guard-description",
        message:
          "Your changes haven't been saved. Discarding them can't be undone.",
        comment:
          "Body of the question shown when someone closes the form with unsaved changes.",
      }),
      keepEditingLabel: t({
        id: "create-edit-form.keep-editing-label",
        message: "Keep editing",
        comment:
          "Button that closes the discard question and returns to the form.",
      }),
      discardLabel: t({
        id: "create-edit-form.discard-label",
        message: "Discard changes",
        comment:
          "Button that closes the form and throws away the unsaved changes. Discard is a verb.",
      }),
      unsavedChanges: t({
        id: "create-edit-form.unsaved-changes",
        message: "Unsaved changes",
        comment:
          "Status in the footer of a page form while it has changes that are not saved.",
      }),
      noChangesReason: t({
        id: "create-edit-form.no-changes-reason",
        message: "No changes to save",
        comment:
          "Why the save button isn't available in an edit form: nothing has changed. A fragment, no period.",
      }),
      errorSummaryTitle: (count) =>
        t({
          id: "create-edit-form.error-summary-title",
          message: plural(count, {
            one: "# field needs attention",
            other: "# fields need attention",
          }),
          comment:
            "Title of the summary shown after a form fails to submit. The number is how many fields have an error.",
        }),
      requiredLabel: t({
        id: "create-edit-form.required-label",
        message: "Required",
        comment:
          "Text that marks a field as required. Declared for completeness; the form does not draw it.",
      }),
    }),
    [t],
  );
}
