import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

export type CountBadgeMessages = {
  /** Read after the number on an attention badge, for example "5 quarantined". */
  needsReviewLabel: string;
  exactCount: (count: number) => string;
  loadingLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useCountBadgeMessages(): CountBadgeMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      needsReviewLabel: t({
        id: "count-badge.needs-attention",
        message: "quarantined",
        comment:
          "Read by screen readers after a number on a badge that counts quarantined package versions, for example 5 quarantined. Lowercase, no number.",
      }),
      exactCount: (count) => format.number(count),
      loadingLabel: t({
        id: "count-badge.loading-label",
        message: "Loading count",
        comment:
          "Read by screen readers while the number on a badge is loading.",
      }),
    }),
    [t, format],
  );
}
