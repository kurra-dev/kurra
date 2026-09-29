import type { LensSwitcherMessages } from "./lens-switcher.types";

const plural = new Intl.PluralRules("en");
const nf = new Intl.NumberFormat("en");

export const lensSwitcherMessages: LensSwitcherMessages = {
  groupLabel: "View",
  lensLabels: { list: "List", table: "Table", timeline: "Timeline" },
  selectedAnnouncement: (lens) => `${lens}, selected`,
  selectionClearedAnnouncement: "Selection cleared",
  resultCountAnnouncement: (count) =>
    `${nf.format(count)} ${plural.select(count) === "one" ? "event" : "events"}`,
};
