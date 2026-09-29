// Default English copy (CC-36).
export type PageHeaderMessages = {
  moreActionsLabel: string;
  showMoreLabel: string;
  showLessLabel: string;
  overflowChipLabel: (count: number) => string;
  condensedLandmarkLabel: string;
  retryLabel: string;
};

export const pageHeaderMessages: PageHeaderMessages = {
  moreActionsLabel: "More actions",
  showMoreLabel: "Show more",
  showLessLabel: "Show less",
  overflowChipLabel: (count) => `${String(count)} more`,
  condensedLandmarkLabel: "Page title and primary action",
  retryLabel: "Retry",
};
