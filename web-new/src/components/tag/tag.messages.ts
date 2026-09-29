// Default English copy (CC-36).
export type TagMessages = {
  removeLabel: (label: string) => string;
  loadingLabel: string;
};

export const tagMessages: TagMessages = {
  removeLabel: (label) => `Remove ${label}`,
  loadingLabel: "Loading",
};
