// Default English copy (CC-36).
export type CountBadgeMessages = {
  needsReviewLabel: string;
  exactCount: (count: number) => string;
  loadingLabel: string;
};

const exact = new Intl.NumberFormat("en-US");

export const countBadgeMessages: CountBadgeMessages = {
  needsReviewLabel: "need review",
  exactCount: (count) => exact.format(count),
  loadingLabel: "Loading",
};
