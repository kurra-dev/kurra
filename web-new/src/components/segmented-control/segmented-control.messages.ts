import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

import { useFormat } from "@/lib/i18n";

import type { SegmentedMessages } from "./segmented-control.types";

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSegmentedMessages(): SegmentedMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      labelWithCount: (label, count) =>
        t({
          id: "segmented-control.label-with-count",
          message: `${{ label }}, ${{ count: format.number(count) }}`,
          comment:
            "Accessible name of a segment that shows a count, and its text when the control collapses into a menu, for example Quarantined, 12.",
        }),
    }),
    [t, format],
  );
}
