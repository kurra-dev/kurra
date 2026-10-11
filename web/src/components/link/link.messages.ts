import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type LinkMessages = { opensInNewTab: string };

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useLinkMessages(): LinkMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      opensInNewTab: t({
        id: "link.opens-in-new-tab",
        message: "opens in a new tab",
        comment:
          "Hidden text read by screen readers after the text of a link that opens in a new browser tab, for example Docs opens in a new tab. Lowercase because it follows the link text.",
      }),
    }),
    [t],
  );
}
