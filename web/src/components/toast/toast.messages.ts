import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type ToastMessages = {
  regionLabel: string;
  dismissLabel: string;
  actionFailed: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useToastMessages(): ToastMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      regionLabel: t({
        id: "toast.region-label",
        message: "Notifications",
        comment:
          "Accessible name of the area where short notifications appear.",
      }),
      dismissLabel: t({
        id: "toast.dismiss-label",
        message: "Dismiss notification",
        comment:
          "Accessible name of the button that closes a notification. The button shows only an icon.",
      }),
      actionFailed: t({
        id: "toast.action-failed",
        message: "Couldn't complete the action. Try again.",
        comment:
          "Shown in a notification when the button on another notification, such as Undo, fails.",
      }),
    }),
    [t],
  );
}
