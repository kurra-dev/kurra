import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import { useFormat } from "@/lib/i18n";

export type TabsMessages = {
  more: string;
  moreLabel: (hiddenCount: number) => string;
  tabName: (label: string, count: number) => string;
  attentionName: (label: string, count: number) => string;
  lockedName: (label: string) => string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useTabsMessages(): TabsMessages {
  const { t } = useLingui();
  const format = useFormat();
  return useMemo(
    () => ({
      more: t({
        id: "tabs.more",
        message: "More",
        comment:
          "Visible label of the button that opens a menu with the tabs that don’t fit in the tab bar.",
      }),
      moreLabel: (hiddenCount) =>
        t({
          id: "tabs.more-label",
          message: plural(hiddenCount, {
            one: "More, # tab",
            other: "More, # tabs",
          }),
          comment:
            "Accessible name of the button that opens the menu of tabs that don’t fit, with how many it holds, for example More, 2 tabs. Starts with the visible label.",
        }),
      tabName: (label, count) =>
        t({
          id: "tabs.tab-name",
          message: `${{ label }}, ${{ count: format.number(count) }}`,
          comment:
            "Accessible name of a tab that shows a count, for example Tokens, 8. Starts with the visible label.",
        }),
      attentionName: (label, count) =>
        t({
          id: "tabs.attention-name",
          message: `${{ label }}, ${plural(count, {
            one: "# quarantined",
            other: "# quarantined",
          })}`,
          comment:
            "Accessible name of a tab whose highlighted count is of quarantined package versions, for example Governance, 5 quarantined. Starts with the visible label.",
        }),
      lockedName: (label) =>
        t({
          id: "tabs.locked-name",
          message: `${{ label }}, locked`,
          comment:
            "Accessible name of a tab the reader can’t use because of their permissions or plan, for example Audit log, locked. Starts with the visible label.",
        }),
    }),
    [t, format],
  );
}
