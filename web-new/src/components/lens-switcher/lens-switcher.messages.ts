import { useMemo } from "react";
import { useLingui } from "@lingui/react/macro";
import { plural } from "@lingui/core/macro";

import type { LensSwitcherMessages } from "./lens-switcher.types";

/** Default copy in the active locale. Callers override single entries through the `messages` prop. */
export function useLensSwitcherMessages(): LensSwitcherMessages {
  const { t } = useLingui();
  return useMemo(
    () => ({
      groupLabel: t({
        id: "lens-switcher.group-label",
        message: "View",
        comment:
          "Accessible name of the control that switches how a list of events is shown: as a list, a table or a timeline. A noun.",
      }),
      lensLabels: {
        list: t({
          id: "lens-switcher.lens-list",
          message: "List",
          comment:
            "Option that shows events as a list. Also the start of its accessible name, so keep it short.",
        }),
        table: t({
          id: "lens-switcher.lens-table",
          message: "Table",
          comment:
            "Option that shows events as a table with columns. Keep it short.",
        }),
        timeline: t({
          id: "lens-switcher.lens-timeline",
          message: "Timeline",
          comment:
            "Option that shows events in time order along a timeline. Keep it short.",
        }),
      },
      selectedAnnouncement: (lens) =>
        t({
          id: "lens-switcher.selected-announcement",
          message: `${{ lens }} view`,
          comment:
            "Announced to screen readers after the reader switched views. The placeholder is the name of the new view, for example Table view.",
        }),
      selectionClearedAnnouncement: t({
        id: "lens-switcher.selection-cleared-announcement",
        message: "Selection cleared",
        comment:
          "Announced after a view switch, because switching views deselects the selected rows.",
      }),
      resultCountAnnouncement: (count) =>
        t({
          id: "lens-switcher.result-count-announcement",
          message: plural(count, { one: "# event", other: "# events" }),
          comment:
            "Announced to screen readers when a view switch changes how many events match, for example 12 events.",
        }),
    }),
    [t],
  );
}
