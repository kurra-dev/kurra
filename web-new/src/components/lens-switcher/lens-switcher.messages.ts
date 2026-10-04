import { numberFormat, pluralRules } from "@/lib/i18n";

import type { LensSwitcherMessages } from "./lens-switcher.types";

const plural = pluralRules();
const nf = numberFormat();

export const lensSwitcherMessages: LensSwitcherMessages = {
  groupLabel: "View",
  lensLabels: { list: "List", table: "Table", timeline: "Timeline" },
  selectedAnnouncement: (lens) => `${lens}, selected`,
  selectionClearedAnnouncement: "Selection cleared",
  resultCountAnnouncement: (count) =>
    `${nf.format(count)} ${plural.select(count) === "one" ? "event" : "events"}`,
};
