import { formatNumber } from "@/lib/i18n";

import type { SegmentedMessages } from "./segmented-control.types";

/** "Quarantined, 12": the accessible name of a segment with a count and the collapsed select text. */
export const segmentedMessages: SegmentedMessages = {
  labelWithCount: (label, count) => `${label}, ${formatNumber(count)}`,
};
