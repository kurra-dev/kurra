import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type SecretInputMessages = {
  showLabel: string;
  hideLabel: string;
  visibleLabel: string;
  clearLabel: string;
  capsLockHint: string;
  onceOnlyNotice: string;
  /** Never includes the value (SEC-06). */
  copiedAnnouncement: string;
  /** Names the Copy control: "Copy token". */
  copyNoun: string;
  setLabel: string;
  /** The Replace button's accessible name. */
  replaceLabel: string;
  /** The Replace button's visible text. */
  replaceShort: string;
  cancelLabel: string;
  updatedLabel: (relative: string) => string;
  justNow: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSecretInputMessages(): SecretInputMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      showLabel: t({
        id: "secret-input.show-label",
        message: "Show value",
        comment:
          "Accessible name of the button that reveals the secret being typed. Pressed state is announced separately.",
      }),
      hideLabel: t({
        id: "secret-input.hide-label",
        message: "Hide value",
        comment:
          "Accessible name of the button that masks the secret being typed again.",
      }),
      visibleLabel: t({
        id: "secret-input.visible-label",
        message: "Visible",
        comment:
          "Short status beside the field while the typed secret is shown in plain text.",
      }),
      clearLabel: t({
        id: "secret-input.clear-label",
        message: "Clear value",
        comment: "Accessible name of the button that empties the secret field.",
      }),
      capsLockHint: t({
        id: "secret-input.caps-lock-hint",
        message: "Caps Lock is on",
        comment:
          "Hint under the secret field while the Caps Lock key is active. Caps Lock is a keyboard key name.",
      }),
      onceOnlyNotice: t({
        id: "secret-input.once-only-notice",
        message: "Copy this token now. Kurra won't show it again.",
        comment:
          "Notice beside a newly created token. The token is shown once and can't be retrieved later.",
      }),
      copiedAnnouncement: t({
        id: "secret-input.copied-announcement",
        message: "Token copied",
        comment:
          "Announced to screen readers after the new token is copied. Never includes the token.",
      }),
      copyNoun: t({
        id: "secret-input.copy-noun",
        message: "token",
        comment:
          "Lowercase noun that completes the Copy button name, for example Copy token.",
      }),
      setLabel: t({
        id: "secret-input.stored-label",
        message: "Stored",
        comment:
          "Status beside a masked secret that Kurra has already stored. The value is never shown again.",
      }),
      replaceLabel: t({
        id: "secret-input.replace-label",
        message: "Replace value",
        comment:
          "Accessible name of the button that starts entering a new secret in place of the stored one. Must contain the visible text Replace.",
      }),
      replaceShort: t({
        id: "secret-input.replace-short",
        message: "Replace",
        comment: "Visible text of the button that replaces the stored secret.",
      }),
      cancelLabel: t({
        id: "secret-input.cancel-label",
        message: "Cancel",
        comment:
          "Button that stops replacing the stored secret and keeps the current one.",
      }),
      updatedLabel: (relative) =>
        t({
          id: "secret-input.updated-label",
          message: `Updated ${relative}`,
          comment:
            "When the stored secret was last set. The placeholder is a relative time such as 3 days ago.",
        }),
      justNow: t({
        id: "secret-input.just-now",
        message: "just now",
        comment:
          "Relative time for less than a minute ago, used after Updated.",
      }),
    }),
    [t],
  );
}
