import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type PopoverMessages = {
  closeLabel: string;
  retryLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function usePopoverMessages(): PopoverMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      closeLabel: t({
        id: "popover.close-label",
        message: "Close",
        comment: "Accessible name of the icon button that closes a popover.",
      }),
      retryLabel: t({
        id: "popover.retry-label",
        message: "Retry",
        comment:
          "Button in a popover that tries again after its content failed to load. A verb.",
      }),
    }),
    [t],
  );
}
