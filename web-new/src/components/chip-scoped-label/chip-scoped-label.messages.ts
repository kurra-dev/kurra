import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

export type ChipMessages = {
  inheritedLabel: string;
  scopedSeparator: string;
  overflowLabel: (count: number) => string;
  /** Accessible name of the popover that lists every chip. */
  overflowPopoverLabel: string;
  loadingLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useChipMessages(): ChipMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      inheritedLabel: t({
        id: "chip-scoped-label.inherited-label",
        message: "Inherited from organization",
        comment:
          "Text of a chip that marks a value set by the organization, which a tenant cannot change.",
      }),
      scopedSeparator: t({
        id: "chip-scoped-label.scoped-separator",
        message: ": ",
        comment:
          "Read by screen readers between a chip's key and its value, for example scope: read.",
      }),
      overflowLabel: (count) =>
        t({
          id: "chip-scoped-label.overflow-label",
          message: plural(count, { one: "Show # more", other: "Show # more" }),
          comment:
            "Accessible name of the button that lists the chips that do not fit, for example Show 4 more. The button shows only a plus sign and the number.",
        }),
      overflowPopoverLabel: t({
        id: "chip-scoped-label.overflow-popover-label",
        message: "All scopes",
        comment:
          "Accessible name of the pop-up that lists every chip in a group, including the ones that did not fit.",
      }),
      loadingLabel: t({
        id: "chip-scoped-label.loading-label",
        message: "Loading chip",
        comment: "Read by screen readers while a chip is loading.",
      }),
    }),
    [t],
  );
}
