import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type DestructiveConfirmMessages = {
  /** `verb` is one of remove, restore, purge, delete or revoke, capitalized, in the active locale. */
  title: (verb: string, objectType: string, objectName: string) => string;
  confirmLabel: (verb: string, objectType: string) => string;
  cancelLabel: string;
  typedLabel: (phrase: string) => string;
  typedHint: (phrase: string) => string;
  nameMatches: string;
  viewInActivity: string;
  /** Not in the contract: the alert when `onConfirm` rejects. */
  genericError: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useDestructiveConfirmMessages(): DestructiveConfirmMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      title: (verb, objectType, objectName) =>
        t({
          id: "destructive-confirm.title",
          message: `${{ verb }} ${{ objectType }} ${{ objectName }}?`,
          comment:
            "Question that titles a confirmation dialog. The first placeholder is the action verb, such as Remove, Purge or Revoke. The second is the kind of object, such as registry or token. The third is the object’s own name, which stays unchanged.",
        }),
      confirmLabel: (verb, objectType) =>
        t({
          id: "destructive-confirm.confirm-label",
          // eslint-disable-next-line lingui/no-single-variables-to-translate -- a catalog entry lets a language reorder the verb and the object
          message: `${{ verb }} ${{ objectType }}`,
          comment:
            "Button that carries out the action. The first placeholder is the action verb, such as Remove, Purge or Revoke. The second is the kind of object, such as registry or token.",
        }),
      cancelLabel: t({
        id: "destructive-confirm.cancel-label",
        message: "Cancel",
        comment:
          "Button that closes the confirmation dialog without carrying out the action.",
      }),
      typedLabel: (phrase) =>
        t({
          id: "destructive-confirm.typed-label",
          message: `Type ${{ phrase }} to confirm`,
          comment:
            "Label of the text field that must match before the action can run. The placeholder is the exact text to type, usually the object’s name. Keep the placeholder text unchanged.",
        }),
      typedHint: (phrase) =>
        t({
          id: "destructive-confirm.typed-hint",
          message: `Type ${{ phrase }} to confirm`,
          comment:
            "Help text under the confirmation field until the typed text matches. The placeholder is the exact text to type. Keep the placeholder text unchanged.",
        }),
      nameMatches: t({
        id: "destructive-confirm.name-matches",
        message: "Matches",
        comment:
          "Shown and announced to screen readers when the typed text matches the required text. The required text can be a name or a phrase.",
      }),
      viewInActivity: t({
        id: "destructive-confirm.view-in-activity",
        message: "View in Activity",
        comment:
          "Button on the notification shown after the action completes. Activity is the name of the page that lists what happened.",
      }),
      genericError: t({
        id: "destructive-confirm.generic-error",
        message: "Couldn’t complete this action. Try again.",
        comment:
          "Error shown in the dialog when the action fails and no more specific reason is known.",
      }),
    }),
    [t],
  );
}
