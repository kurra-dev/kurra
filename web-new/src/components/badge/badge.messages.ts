import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type BadgeMessages = { loadingLabel: string };

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useBadgeMessages(): BadgeMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      loadingLabel: t({
        id: "badge.loading-label",
        message: "Loading badge",
        comment:
          "Read by screen readers while a small status label, called a badge, is loading.",
      }),
    }),
    [t],
  );
}
