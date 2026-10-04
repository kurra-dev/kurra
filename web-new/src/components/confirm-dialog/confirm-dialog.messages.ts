import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type ConfirmDialogMessages = {
  closeLabel: string;
  cancelLabel: string;
  typedLabel: (expected: string) => string;
  mismatchHelper: (expected: string) => string;
  matchStatus: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useConfirmDialogMessages(): ConfirmDialogMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      closeLabel: t({
        id: "confirm-dialog.close-label",
        message: "Close",
        comment:
          "Accessible name of the icon button that closes a confirmation dialog without confirming. It acts as Cancel.",
      }),
      cancelLabel: t({
        id: "confirm-dialog.cancel-label",
        message: "Cancel",
        comment:
          "Button that closes a confirmation dialog without carrying out the action.",
      }),
      typedLabel: (expected) =>
        t({
          id: "confirm-dialog.typed-label",
          message: `Type ${{ expected }} to confirm`,
          comment:
            "Label of the text field in a confirmation dialog. The placeholder is the exact text the person must type, such as a name or a phrase like revoke 3. Keep the placeholder text unchanged.",
        }),
      mismatchHelper: (expected) =>
        t({
          id: "confirm-dialog.mismatch-helper",
          message: `Enter ${{ expected }} exactly as shown.`,
          comment:
            "Help text under the confirmation field until the typed text matches. The placeholder is the exact text to type. Keep the placeholder text unchanged.",
        }),
      matchStatus: t({
        id: "confirm-dialog.match-status",
        message: "Matches",
        comment:
          "Shown and announced to screen readers when the typed text matches the required text. The required text can be a name or a phrase.",
      }),
    }),
    [t],
  );
}
