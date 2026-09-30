// Default English copy (CC-36).
export type ListMessages = {
  loadingLabel: string;
  emptyLabel: string;
  retryLabel: string;
  moreFactsText: (count: number) => string;
  moreFactsLabel: (count: number) => string;
};

export const listMessages: ListMessages = {
  loadingLabel: "Loading",
  emptyLabel: "No items",
  retryLabel: "Retry",
  moreFactsText: (count) => `+${count}`,
  moreFactsLabel: (count) =>
    `Show ${count} more ${count === 1 ? "detail" : "details"}`,
};
