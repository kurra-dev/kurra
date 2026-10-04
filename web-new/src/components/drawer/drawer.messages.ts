import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type DrawerMessages = {
  closeLabel: string;
  openAsPageLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useDrawerMessages(): DrawerMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      closeLabel: t({
        id: "drawer.close-label",
        message: "Close",
        comment:
          "Accessible name of the icon button in a drawer header that closes the drawer.",
      }),
      openAsPageLabel: t({
        id: "drawer.open-as-page-label",
        message: "Open as page",
        comment:
          "Link in a drawer header that opens the same content on its own page.",
      }),
    }),
    [t],
  );
}
