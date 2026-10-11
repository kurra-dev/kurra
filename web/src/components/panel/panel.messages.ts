import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type PanelMessages = {
  collapseLabel: string;
  expandLabel: string;
  lockedLabel: string;
  loadingLabel: string;
  retryLabel: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function usePanelMessages(): PanelMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      collapseLabel: t({
        id: "panel.collapse-label",
        message: "Collapse panel",
        comment:
          "Hidden label of the toggle in a panel header when the panel is open and the toggle has no visible text. Selecting it collapses the panel.",
      }),
      expandLabel: t({
        id: "panel.expand-label",
        message: "Expand panel",
        comment:
          "Hidden label of the toggle in a panel header when the panel is collapsed and the toggle has no visible text. Selecting it expands the panel.",
      }),
      lockedLabel: t({
        id: "panel.locked-label",
        message: "Requires Enterprise",
        comment:
          "Hidden label read before the title of a panel whose feature is not in the current plan. Enterprise is a plan name.",
      }),
      loadingLabel: t({
        id: "panel.loading-label",
        message: "Loading content",
        comment: "Hidden label read while the content of a panel is loading.",
      }),
      retryLabel: t({
        id: "panel.retry-label",
        message: "Retry",
        comment:
          "Button in a panel that tries again after its content failed to load. A verb.",
      }),
    }),
    [t],
  );
}
