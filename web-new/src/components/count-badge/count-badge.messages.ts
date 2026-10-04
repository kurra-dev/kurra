import { numberFormat } from "@/lib/i18n";

// Default English copy (CC-36).
export type CountBadgeMessages = {
  needsReviewLabel: string;
  exactCount: (count: number) => string;
  loadingLabel: string;
};

const exact = numberFormat();

export const countBadgeMessages: CountBadgeMessages = {
  needsReviewLabel: "need review",
  exactCount: (count) => exact.format(count),
  loadingLabel: "Loading",
};
