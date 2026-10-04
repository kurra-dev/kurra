import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type FormLayoutMessages = {
  errorSummaryTitle: (count: number) => string;
  guardTitle: string;
  guardDescription: string;
  keepEditing: string;
  discard: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useFormLayoutMessages(): FormLayoutMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      errorSummaryTitle: (count) =>
        t({
          id: "form-layout.error-summary-title",
          message: plural(count, {
            one: "# field needs attention",
            other: "# fields need attention",
          }),
          comment:
            "Title of the summary shown after a form fails to submit. The number is how many fields have an error.",
        }),
      guardTitle: t({
        id: "form-layout.guard-title",
        message: "Discard changes?",
        comment:
          "Title of the question shown when someone tries to leave a form with unsaved changes.",
      }),
      guardDescription: t({
        id: "form-layout.guard-description",
        message:
          "Your changes haven’t been saved. Discarding them can’t be undone.",
        comment:
          "Body of the question shown when someone tries to leave a form with unsaved changes.",
      }),
      keepEditing: t({
        id: "form-layout.keep-editing",
        message: "Keep editing",
        comment:
          "Button that closes the discard question and returns to the form.",
      }),
      discard: t({
        id: "form-layout.discard",
        message: "Discard changes",
        comment:
          "Button that leaves the form and throws away the unsaved changes. Discard is a verb.",
      }),
    }),
    [t],
  );
}
