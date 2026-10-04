import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type InlineAlertMessages = {
  infoLabel: string;
  successLabel: string;
  warningLabel: string;
  errorLabel: string;
  dismissLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useInlineAlertMessages(): InlineAlertMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      infoLabel: t({
        id: "inline-alert.info-label",
        message: "Information",
        comment:
          "Read by screen readers before the text of an informational message, followed by a colon.",
      }),
      successLabel: t({
        id: "inline-alert.success-label",
        message: "Success",
        comment:
          "Read by screen readers before the text of a message that reports something went well, followed by a colon.",
      }),
      warningLabel: t({
        id: "inline-alert.warning-label",
        message: "Warning",
        comment:
          "Read by screen readers before the text of a warning, followed by a colon.",
      }),
      errorLabel: t({
        id: "inline-alert.error-label",
        message: "Error",
        comment:
          "Read by screen readers before the text of an error message, followed by a colon.",
      }),
      dismissLabel: t({
        id: "inline-alert.dismiss-label",
        message: "Dismiss message",
        comment:
          "Accessible name of the button that closes an inline message. The button shows only an icon.",
      }),
    }),
    [t],
  );
}
