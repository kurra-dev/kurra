import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type SkeletonMessages = {
  loadedAnnouncement: (label: string, rowCount?: number) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSkeletonMessages(): SkeletonMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      loadedAnnouncement: (label, rowCount) =>
        rowCount === undefined
          ? t({
              id: "skeleton.loaded-announcement",
              message: `${label} loaded`,
              comment:
                "Announced to screen readers when a region finishes loading. The placeholder is the region's name, for example Registries.",
            })
          : t({
              id: "skeleton.loaded-announcement-rows",
              message: `${{ label }} loaded, ${plural(rowCount, {
                one: "# row",
                other: "# rows",
              })}`,
              comment:
                "Announced to screen readers when a table or list finishes loading. The first placeholder is the region's name, for example Registries. The number is how many rows loaded.",
            }),
    }),
    [t],
  );
}
