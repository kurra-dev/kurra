import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type DescriptionListMessages = {
  emptyValueLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useDescriptionListMessages(): DescriptionListMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      emptyValueLabel: t({
        id: "description-list.empty-value",
        message: "No value",
        comment:
          "Screen reader text for a detail that has no value. Sighted readers see a dash.",
      }),
    }),
    [t],
  );
}
