import type { SegmentedMessages } from "./segmented-control.types";

/** "Quarantined, 12": the accessible name of a segment with a count and the collapsed select text. */
export const segmentedMessages: SegmentedMessages = {
  labelWithCount: (label, count) =>
    `${label}, ${new Intl.NumberFormat("en").format(count)}`,
};
