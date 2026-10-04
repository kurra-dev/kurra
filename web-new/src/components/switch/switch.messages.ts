import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";

export type SwitchMessages = {
  onText: string;
  offText: string;
  pendingAnnouncement: string;
};

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useSwitchMessages(): SwitchMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      onText: t({
        id: "switch.on-text",
        message: "On",
        comment:
          "Shown beside a switch that is turned on. Short, because it sits next to the switch.",
      }),
      offText: t({
        id: "switch.off-text",
        message: "Off",
        comment:
          "Shown beside a switch that is turned off. Short, because it sits next to the switch.",
      }),
      pendingAnnouncement: t({
        id: "switch.pending-announcement",
        message: "Saving",
        comment:
          "Announced to screen readers while a change made with a switch is being saved.",
      }),
    }),
    [t],
  );
}
