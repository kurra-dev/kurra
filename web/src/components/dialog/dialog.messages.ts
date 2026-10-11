import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type DialogMessages = {
  closeLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useDialogMessages(): DialogMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      closeLabel: t({
        id: "dialog.close-label",
        message: "Close",
        comment:
          "Accessible name of the icon button in a dialog header that closes the dialog.",
      }),
    }),
    [t],
  );
}
