export type SearchFieldMessages = {
  clearLabel: string;
  triggerLabel: string;
  resultCount: (count: number) => string;
};

export const searchFieldMessages: SearchFieldMessages = {
  clearLabel: "Clear search",
  triggerLabel: "Search",
  resultCount: (count) => `${count} ${count === 1 ? "result" : "results"}`,
};
