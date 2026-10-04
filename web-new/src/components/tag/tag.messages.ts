import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type TagMessages = {
  removeLabel: (label: string) => string;
  loadingLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useTagMessages(): TagMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      removeLabel: (label) =>
        t({
          id: "tag.remove-label",
          message: `Remove ${{ label }}`,
          comment:
            "Accessible name of the button that takes a tag off a list or a filter. The placeholder is the tag's text, for example Remove npm. The button shows only an icon.",
        }),
      loadingLabel: t({
        id: "tag.loading-label",
        message: "Loading tag",
        comment: "Read by screen readers while a tag is loading.",
      }),
    }),
    [t],
  );
}
